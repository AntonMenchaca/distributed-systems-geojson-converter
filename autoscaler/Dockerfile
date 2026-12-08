# Build from the repo root: docker build -f autoscaler/Dockerfile .
# The root context lets the build see ../jobstore (go.mod replace).
FROM golang:1.27.1 AS build
WORKDIR /src
COPY jobstore/ ./jobstore/
COPY autoscaler/go.mod autoscaler/go.sum ./autoscaler/
RUN cd autoscaler && go mod download
COPY autoscaler/cmd ./autoscaler/cmd
COPY autoscaler/internal ./autoscaler/internal
RUN cd autoscaler && CGO_ENABLED=0 GOOS=linux go build -o /out/autoscaler ./cmd/autoscaler

# A static binary needs only CA certificates (for the AWS endpoints) and a writable /tmp for
# the local scaling.csv.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/autoscaler /autoscaler
ENV SCALING_CSV=/tmp/scaling.csv
ENTRYPOINT ["/autoscaler"]
