package awsx

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/AntonMenchaca/distributed-systems-geojson-converter/autoscaler/internal/scale"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

type fakeECS struct {
	out    *ecs.DescribeServicesOutput
	update *ecs.UpdateServiceInput
}

func (f *fakeECS) DescribeServices(_ context.Context, in *ecs.DescribeServicesInput, _ ...func(*ecs.Options)) (*ecs.DescribeServicesOutput, error) {
	return f.out, nil
}

func (f *fakeECS) UpdateService(_ context.Context, in *ecs.UpdateServiceInput, _ ...func(*ecs.Options)) (*ecs.UpdateServiceOutput, error) {
	f.update = in
	return &ecs.UpdateServiceOutput{}, nil
}

func TestECS(t *testing.T) {
	f := &fakeECS{out: &ecs.DescribeServicesOutput{Services: []ecstypes.Service{{DesiredCount: 4, RunningCount: 3}}}}
	e := ECS{Client: f, Cluster: "gc-anton-cluster"}
	d, r, err := e.Describe(context.Background(), "gc-anton-worker")
	if err != nil || d != 4 || r != 3 {
		t.Fatalf("%d %d %v", d, r, err)
	}
	if err := e.SetDesired(context.Background(), "gc-anton-worker", 7); err != nil {
		t.Fatal(err)
	}
	if *f.update.Cluster != "gc-anton-cluster" || *f.update.Service != "gc-anton-worker" || *f.update.DesiredCount != 7 || f.update.TaskDefinition != nil {
		t.Fatalf("update %+v", f.update)
	}
	f.out = &ecs.DescribeServicesOutput{Failures: []ecstypes.Failure{{Reason: aws.String("MISSING")}}}
	if _, _, err := e.Describe(context.Background(), "x"); err == nil || !strings.Contains(err.Error(), "MISSING") {
		t.Fatalf("missing service: %v", err)
	}
}

func TestLogECS(t *testing.T) {
	l := &LogECS{Initial: 2, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if d, r, _ := l.Describe(context.Background(), "svc"); d != 2 || r != 2 {
		t.Fatalf("%d %d", d, r)
	}
	_ = l.SetDesired(context.Background(), "svc", 5)
	if d, r, _ := l.Describe(context.Background(), "svc"); d != 5 || r != 5 {
		t.Fatalf("%d %d", d, r)
	}
}

type fakeSQS struct {
	attrs map[string]string
	err   error
}

func (f fakeSQS) GetQueueAttributes(_ context.Context, in *sqs.GetQueueAttributesInput, _ ...func(*sqs.Options)) (*sqs.GetQueueAttributesOutput, error) {
	return &sqs.GetQueueAttributesOutput{Attributes: f.attrs}, f.err
}

func TestSQSDepth(t *testing.T) {
	q := SQSDepth{Client: fakeSQS{attrs: map[string]string{"ApproximateNumberOfMessages": "7", "ApproximateNumberOfMessagesNotVisible": "4"}},
		URLs: map[string]string{"jobs": "http://q/jobs"}}
	if n, err := q.Depth(context.Background(), "jobs"); err != nil || n != 11 {
		t.Fatalf("%d %v", n, err)
	}
	if _, err := q.Depth(context.Background(), "jobs-small"); err == nil {
		t.Fatal("unknown queue accepted")
	}
	q.Client = fakeSQS{err: errors.New("down")}
	if _, err := q.Depth(context.Background(), "jobs"); err == nil {
		t.Fatal("error swallowed")
	}
}

type fakeCW struct {
	in  *cloudwatch.GetMetricDataInput
	out *cloudwatch.GetMetricDataOutput
}

func (f *fakeCW) GetMetricData(_ context.Context, in *cloudwatch.GetMetricDataInput, _ ...func(*cloudwatch.Options)) (*cloudwatch.GetMetricDataOutput, error) {
	f.in = in
	return f.out, nil
}

func TestInsights(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 42, 0, time.UTC)
	f := &fakeCW{out: &cloudwatch.GetMetricDataOutput{MetricDataResults: []cwtypes.MetricDataResult{{Id: aws.String("pct"), Values: []float64{72.5, 10}}}}}
	c := Insights{Client: f, Cluster: "gc-anton-cluster", Now: func() time.Time { return now }}
	v, err := c.Average(context.Background(), "gc-anton-worker", "memory")
	if err != nil || v != 72.5 {
		t.Fatalf("%v %v", v, err)
	}
	used := f.in.MetricDataQueries[0].MetricStat
	if *used.Metric.MetricName != "MemoryUtilized" || *f.in.MetricDataQueries[1].MetricStat.Metric.MetricName != "MemoryReserved" ||
		*used.Metric.Namespace != "ECS/ContainerInsights" || *used.Period != 60 || *used.Metric.Dimensions[1].Value != "gc-anton-worker" ||
		!f.in.EndTime.Equal(now.Truncate(time.Minute)) || !f.in.StartTime.Equal(now.Truncate(time.Minute).Add(-5*time.Minute)) {
		t.Fatalf("query %+v", f.in)
	}
	f.out = &cloudwatch.GetMetricDataOutput{MetricDataResults: []cwtypes.MetricDataResult{{Id: aws.String("pct")}}}
	if _, err := c.Average(context.Background(), "svc", "cpu"); !errors.Is(err, scale.ErrNoData) {
		t.Fatalf("no data: %v", err)
	}
	if _, err := c.Average(context.Background(), "svc", "disk"); err == nil {
		t.Fatal("unknown metric accepted")
	}
}
