// Package awsx holds the autoscaler's real clients behind the scale package's interfaces:
// ECS (or a log-only fake for local runs), SQS depth, Container Insights utilization, and the
// S3 copy of scaling.csv. Endpoints come from the SDK's standard environment (AWS_ENDPOINT_URL,
// AWS_ENDPOINT_URL_SQS, AWS_ENDPOINT_URL_DYNAMODB, ...), so locally they point at LocalStack
// and DynamoDB Local.
package awsx

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/AntonMenchaca/distributed-systems-geojson-converter/autoscaler/internal/scale"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
)

// ECSAPI is the part of the ECS client ECS uses.
type ECSAPI interface {
	DescribeServices(ctx context.Context, in *ecs.DescribeServicesInput, opts ...func(*ecs.Options)) (*ecs.DescribeServicesOutput, error)
	UpdateService(ctx context.Context, in *ecs.UpdateServiceInput, opts ...func(*ecs.Options)) (*ecs.UpdateServiceOutput, error)
}

// ECS is scale.Services on a real cluster: ecs:DescribeServices and ecs:UpdateService
// (desiredCount only). Scale-in protection and SIGTERM drain are the worker's job.
type ECS struct {
	Client  ECSAPI
	Cluster string
}

func (e ECS) Describe(ctx context.Context, service string) (int, int, error) {
	out, err := e.Client.DescribeServices(ctx, &ecs.DescribeServicesInput{Cluster: &e.Cluster, Services: []string{service}})
	if err != nil {
		return 0, 0, err
	}
	if len(out.Services) != 1 {
		reason := "not found"
		if len(out.Failures) > 0 && out.Failures[0].Reason != nil {
			reason = *out.Failures[0].Reason
		}
		return 0, 0, fmt.Errorf("service %s in %s: %s", service, e.Cluster, reason)
	}
	s := out.Services[0]
	return int(s.DesiredCount), int(s.RunningCount), nil
}

func (e ECS) SetDesired(ctx context.Context, service string, n int) error {
	_, err := e.Client.UpdateService(ctx, &ecs.UpdateServiceInput{
		Cluster: &e.Cluster, Service: &service, DesiredCount: aws.Int32(int32(n)),
	})
	return err
}

// LogECS is ECS_MODE=log: a local stand-in that only logs. Every service starts at Initial
// tasks; SetDesired takes effect at once, so running always equals desired.
type LogECS struct {
	Initial int
	Logger  *slog.Logger

	mu      sync.Mutex
	desired map[string]int
}

func (l *LogECS) Describe(_ context.Context, service string) (int, int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n, ok := l.desired[service]
	if !ok {
		n = l.Initial
	}
	return n, n, nil
}

func (l *LogECS) SetDesired(_ context.Context, service string, n int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.desired == nil {
		l.desired = map[string]int{}
	}
	l.Logger.Info("ECS_MODE=log: would update service", "service", service, "desired_count", n)
	l.desired[service] = n
	return nil
}

// SQSAPI is the part of the SQS client SQSDepth uses.
type SQSAPI interface {
	GetQueueAttributes(ctx context.Context, in *sqs.GetQueueAttributesInput, opts ...func(*sqs.Options)) (*sqs.GetQueueAttributesOutput, error)
}

// SQSDepth is scale.QueueDepth: visible plus in-flight messages. URLs maps queue name (jobs,
// jobs-small, jobs-large) to URL.
type SQSDepth struct {
	Client SQSAPI
	URLs   map[string]string
}

func (q SQSDepth) Depth(ctx context.Context, queue string) (int, error) {
	url, ok := q.URLs[queue]
	if !ok {
		return 0, fmt.Errorf("no URL for queue %s", queue)
	}
	out, err := q.Client.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{
		QueueUrl: &url,
		AttributeNames: []sqstypes.QueueAttributeName{
			sqstypes.QueueAttributeNameApproximateNumberOfMessages,
			sqstypes.QueueAttributeNameApproximateNumberOfMessagesNotVisible,
		},
	})
	if err != nil {
		return 0, err
	}
	total := 0
	for _, k := range []sqstypes.QueueAttributeName{
		sqstypes.QueueAttributeNameApproximateNumberOfMessages,
		sqstypes.QueueAttributeNameApproximateNumberOfMessagesNotVisible,
	} {
		n, err := strconv.Atoi(out.Attributes[string(k)])
		if err != nil {
			return 0, fmt.Errorf("%s=%q: %w", k, out.Attributes[string(k)], err)
		}
		total += n
	}
	return total, nil
}

// CloudWatchAPI is the part of the CloudWatch client Insights uses.
type CloudWatchAPI interface {
	GetMetricData(ctx context.Context, in *cloudwatch.GetMetricDataInput, opts ...func(*cloudwatch.Options)) (*cloudwatch.GetMetricDataOutput, error)
}

// Insights is scale.Utilization from Container Insights (the cluster has it on, "enhanced"):
// 100 x <Metric>Utilized / <Metric>Reserved for the service, 1-minute averages, newest
// datapoint in the last Window. Container Insights lags a minute or two, so Window is a few
// minutes; no datapoint at all is scale.ErrNoData and the loop holds.
type Insights struct {
	Client  CloudWatchAPI
	Cluster string
	Window  time.Duration // default 5 min
	Now     func() time.Time
}

func (c Insights) Average(ctx context.Context, service, metric string) (float64, error) {
	name := map[string]string{"cpu": "Cpu", "memory": "Memory"}[metric]
	if name == "" {
		return 0, fmt.Errorf("metric %q: want cpu or memory", metric)
	}
	window := c.Window
	if window == 0 {
		window = 5 * time.Minute
	}
	end := c.Now().UTC().Truncate(time.Minute)
	q := func(id, metricName string) cwtypes.MetricDataQuery {
		return cwtypes.MetricDataQuery{
			Id:         aws.String(id),
			ReturnData: aws.Bool(false),
			MetricStat: &cwtypes.MetricStat{
				Metric: &cwtypes.Metric{
					Namespace:  aws.String("ECS/ContainerInsights"),
					MetricName: aws.String(metricName),
					Dimensions: []cwtypes.Dimension{
						{Name: aws.String("ClusterName"), Value: aws.String(c.Cluster)},
						{Name: aws.String("ServiceName"), Value: aws.String(service)},
					},
				},
				Period: aws.Int32(60),
				Stat:   aws.String("Average"),
			},
		}
	}
	out, err := c.Client.GetMetricData(ctx, &cloudwatch.GetMetricDataInput{
		StartTime: aws.Time(end.Add(-window)),
		EndTime:   aws.Time(end),
		ScanBy:    cwtypes.ScanByTimestampDescending,
		MetricDataQueries: []cwtypes.MetricDataQuery{
			q("used", name+"Utilized"),
			q("reserved", name+"Reserved"),
			{Id: aws.String("pct"), Expression: aws.String("100 * used / reserved"), ReturnData: aws.Bool(true)},
		},
	})
	if err != nil {
		return 0, err
	}
	for _, r := range out.MetricDataResults {
		if aws.ToString(r.Id) == "pct" && len(r.Values) > 0 {
			return r.Values[0], nil // newest first (ScanByTimestampDescending)
		}
	}
	return 0, scale.ErrNoData
}

// S3API is the part of the S3 client Uploader uses.
type S3API interface {
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
}

// Uploader replaces s3://Bucket/Key with the whole scaling.csv after every tick.
type Uploader struct {
	Client S3API
	Bucket string
	Key    string
}

func (u Uploader) Upload(ctx context.Context, b []byte) error {
	_, err := u.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: &u.Bucket, Key: &u.Key, Body: bytes.NewReader(b), ContentType: aws.String("text/csv"),
	})
	return err
}
