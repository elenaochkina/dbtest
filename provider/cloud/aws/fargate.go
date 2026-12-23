package aws

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/elenaochkina/dbtest/harness"
	"github.com/elenaochkina/dbtest/telemetry"
)

// fargateRunner runs containers as ECS Fargate tasks, one task per container.
type fargateRunner struct {
	ecs  *ecs.Client
	logs *cloudwatchlogs.Client
	cfg  fargateConfig
	tel  *telemetry.Telemetry
}

type fargateConfig struct {
	cluster          string
	subnetIDs        []string
	securityGroupIDs []string
	logGroup         string
}

// newFargateRunner builds a Fargate runner from the cloud's config.
func newFargateRunner(config awssdk.Config, tel *telemetry.Telemetry) (harness.Runner, error) {
	cfg := loadFargateConfig()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &fargateRunner{
		ecs:  ecs.NewFromConfig(config),
		logs: cloudwatchlogs.NewFromConfig(config),
		cfg:  cfg,
		tel:  tel,
	}, nil
}

// Run starts a task and returns once it is RUNNING. RunTask reports a task as
// PROVISIONING, so returning earlier would hand back a container that is not
// yet accepting work.
func (r *fargateRunner) Run(ctx context.Context, spec harness.Spec) (harness.Handle, error) {
	container, err := r.containerName(ctx, spec.Image)
	if err != nil {
		return harness.Handle{}, err
	}

	input := &ecs.RunTaskInput{
		Cluster:        awssdk.String(r.cfg.cluster),
		TaskDefinition: awssdk.String(spec.Image),
		LaunchType:     ecstypes.LaunchTypeFargate,
		NetworkConfiguration: &ecstypes.NetworkConfiguration{
			AwsvpcConfiguration: &ecstypes.AwsVpcConfiguration{
				Subnets:        r.cfg.subnetIDs,
				SecurityGroups: r.cfg.securityGroupIDs,
				AssignPublicIp: ecstypes.AssignPublicIpEnabled,
			},
		},
		Overrides: &ecstypes.TaskOverride{
			ContainerOverrides: []ecstypes.ContainerOverride{{
				Name:    awssdk.String(container),
				Command: spec.Args,
			}},
		},
	}
	if spec.Key != "" {
		input.StartedBy = awssdk.String(keyTag(spec.Key))
		input.ClientToken = input.StartedBy
	}
	out, err := r.ecs.RunTask(ctx, input)
	if err != nil {
		return harness.Handle{}, fmt.Errorf("run task %q: %w", spec.Image, err)
	}
	// A rejected task is reported in Failures rather than as an error.
	if len(out.Failures) > 0 {
		f := out.Failures[0]
		return harness.Handle{}, fmt.Errorf("run task %q rejected: %s %s",
			spec.Image, awssdk.ToString(f.Reason), awssdk.ToString(f.Detail))
	}
	if len(out.Tasks) == 0 {
		return harness.Handle{}, fmt.Errorf("run task %q returned no task", spec.Image)
	}
	arn := awssdk.ToString(out.Tasks[0].TaskArn)

	if err := r.waitRunning(ctx, arn); err != nil {
		return harness.Handle{}, err
	}
	if r.tel != nil {
		r.tel.Logger.Info("started harness task",
			slog.String("task_arn", arn),
			slog.String("task_definition", spec.Image),
			slog.String("container", container),
		)
	}
	return harness.Handle{ID: arn, SelfExits: spec.SelfExits}, nil
}

// Stop terminates the task unless it exits on its own, then returns its output.
func (r *fargateRunner) Stop(ctx context.Context, h harness.Handle) ([]byte, error) {
	if !h.SelfExits {
		if _, err := r.ecs.StopTask(ctx, &ecs.StopTaskInput{
			Cluster: awssdk.String(r.cfg.cluster),
			Task:    awssdk.String(h.ID),
			Reason:  awssdk.String("harness stop"),
		}); err != nil && !isMissing(err) {
			return nil, fmt.Errorf("stop task: %w", err)
		}
	}

	task, err := r.waitStopped(ctx, h.ID)
	if err != nil {
		return nil, err
	}

	// Both run on a fresh context, since the failure being handled here is often ctx expiring.
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()

	out, collectErr := r.collect(cctx, task)

	if code := exitCode(task); code != 0 {
		return out, fmt.Errorf("container exited %d: %s", code, harness.Tail(out))
	}
	if collectErr != nil {
		return out, collectErr
	}
	return out, nil
}

// Find returns the task started with spec.Key, running or stopped. Stopped
// tasks stay listed for about an hour.
func (r *fargateRunner) Find(ctx context.Context, spec harness.Spec) (harness.Handle, bool, error) {
	if spec.Key == "" {
		return harness.Handle{}, false, errors.New("find needs a key")
	}
	for _, status := range []ecstypes.DesiredStatus{ecstypes.DesiredStatusRunning, ecstypes.DesiredStatusStopped} {
		out, err := r.ecs.ListTasks(ctx, &ecs.ListTasksInput{
			Cluster:       awssdk.String(r.cfg.cluster),
			StartedBy:     awssdk.String(keyTag(spec.Key)),
			DesiredStatus: status,
		})
		if err != nil {
			return harness.Handle{}, false, fmt.Errorf("list tasks: %w", err)
		}
		if len(out.TaskArns) > 0 {
			return harness.Handle{ID: out.TaskArns[0], SelfExits: spec.SelfExits}, true, nil
		}
	}
	return harness.Handle{}, false, nil
}

// Exited reports whether the task is STOPPED. A task ECS no longer describes has stopped.
func (r *fargateRunner) Exited(ctx context.Context, h harness.Handle) (bool, error) {
	out, err := r.ecs.DescribeTasks(ctx, &ecs.DescribeTasksInput{
		Cluster: awssdk.String(r.cfg.cluster),
		Tasks:   []string{h.ID},
	})
	if err != nil {
		return false, fmt.Errorf("describe task %s: %w", h.ID, err)
	}
	if len(out.Tasks) == 0 {
		return true, nil
	}
	return awssdk.ToString(out.Tasks[0].LastStatus) == "STOPPED", nil
}

// keyTag returns the first 32 hex characters of key's SHA-256, which fits
// startedBy and clientToken.
func keyTag(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])[:32]
}

func loadFargateConfig() fargateConfig {
	return fargateConfig{
		cluster:          os.Getenv("AWS_ECS_CLUSTER"),
		subnetIDs:        splitNonEmpty(os.Getenv("AWS_ECS_SUBNET_IDS"), ","),
		securityGroupIDs: splitNonEmpty(os.Getenv("AWS_ECS_SECURITY_GROUP_IDS"), ","),
		logGroup:         os.Getenv("AWS_ECS_LOG_GROUP"),
	}
}

// validate fails at construction, so a worker throws an error immediately.
func (c fargateConfig) validate() error {
	var missing []string
	if c.cluster == "" {
		missing = append(missing, "AWS_ECS_CLUSTER")
	}
	if len(c.subnetIDs) == 0 {
		missing = append(missing, "AWS_ECS_SUBNET_IDS")
	}
	if len(c.securityGroupIDs) == 0 {
		missing = append(missing, "AWS_ECS_SECURITY_GROUP_IDS")
	}
	if c.logGroup == "" {
		missing = append(missing, "AWS_ECS_LOG_GROUP")
	}
	if len(missing) > 0 {
		return fmt.Errorf("fargate runner needs %s", strings.Join(missing, ", "))
	}
	return nil
}

// describeContainer returns the task definition's container name and its log
// stream prefix. RunTask overrides address the container by name, and the log
// stream is named after both.
func (r *fargateRunner) describeContainer(ctx context.Context, taskDef string) (name, prefix string, err error) {
	out, err := r.ecs.DescribeTaskDefinition(ctx, &ecs.DescribeTaskDefinitionInput{
		TaskDefinition: awssdk.String(taskDef),
	})
	if err != nil {
		return "", "", fmt.Errorf("describe task definition %q: %w", taskDef, err)
	}
	defs := out.TaskDefinition.ContainerDefinitions
	if len(defs) == 0 {
		return "", "", fmt.Errorf("task definition %q has no container", taskDef)
	}
	name = awssdk.ToString(defs[0].Name)
	if defs[0].LogConfiguration != nil {
		prefix = defs[0].LogConfiguration.Options["awslogs-stream-prefix"]
	}
	return name, prefix, nil
}

func (r *fargateRunner) containerName(ctx context.Context, taskDef string) (string, error) {
	name, _, err := r.describeContainer(ctx, taskDef)
	return name, err
}

// waitRunning polls until the task is RUNNING. A task that goes straight to
// STOPPED never ran, and its stoppedReason says why.
func (r *fargateRunner) waitRunning(ctx context.Context, arn string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	for {
		task, err := r.describeTask(ctx, arn)
		if err != nil {
			return err
		}
		switch awssdk.ToString(task.LastStatus) {
		case "RUNNING":
			return nil
		case "STOPPED":
			return fmt.Errorf("task %s stopped before running: %s", arn, stopReason(task))
		}
		if err := pause(ctx, 2*time.Second); err != nil {
			return fmt.Errorf("task %s did not reach RUNNING: %w", arn, err)
		}
	}
}

func (r *fargateRunner) waitStopped(ctx context.Context, arn string) (*ecstypes.Task, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	defer cancel()

	for {
		task, err := r.describeTask(ctx, arn)
		if err != nil {
			return nil, err
		}
		if awssdk.ToString(task.LastStatus) == "STOPPED" {
			return task, nil
		}
		if err := pause(ctx, 2*time.Second); err != nil {
			return nil, fmt.Errorf("task %s did not stop: %w", arn, err)
		}
	}
}

func (r *fargateRunner) describeTask(ctx context.Context, arn string) (*ecstypes.Task, error) {
	out, err := r.ecs.DescribeTasks(ctx, &ecs.DescribeTasksInput{
		Cluster: awssdk.String(r.cfg.cluster),
		Tasks:   []string{arn},
	})
	if err != nil {
		return nil, fmt.Errorf("describe task %s: %w", arn, err)
	}
	if len(out.Tasks) == 0 {
		return nil, fmt.Errorf("task %s not found", arn)
	}
	return &out.Tasks[0], nil
}

// collect returns the task's output.
// Poll until the event count settles.
func (r *fargateRunner) collect(ctx context.Context, task *ecstypes.Task) ([]byte, error) {
	stream, err := r.streamName(ctx, task)
	if err != nil {
		return nil, err
	}

	var last []byte
	stable := 0
	for {
		out, err := r.readStream(ctx, stream, time.Time{})
		if err != nil {
			if !isMissing(err) {
				return nil, err
			}
			out = nil // the stream appears only once the first event lands
		}
		if len(out) > 0 && len(out) == len(last) {
			stable++
			if stable >= 2 {
				return out, nil
			}
		} else {
			stable = 0
		}
		last = out

		if err := pause(ctx, 2*time.Second); err != nil {
			if len(last) > 0 {
				return last, nil
			}
			return nil, fmt.Errorf("no output from stream %q: %w", stream, err)
		}
	}
}

// Output returns the task's log events since the given time, none before
// the first lands.
func (r *fargateRunner) Output(ctx context.Context, h harness.Handle, since time.Time) ([]byte, error) {
	task, err := r.describeTask(ctx, h.ID)
	if err != nil {
		return nil, err
	}
	stream, err := r.streamName(ctx, task)
	if err != nil {
		return nil, err
	}
	out, err := r.readStream(ctx, stream, since)
	if isMissing(err) {
		return nil, nil
	}
	return out, err
}

// streamName returns the CloudWatch log stream of the task's container.
func (r *fargateRunner) streamName(ctx context.Context, task *ecstypes.Task) (string, error) {
	_, prefix, err := r.describeContainer(ctx, awssdk.ToString(task.TaskDefinitionArn))
	if err != nil {
		return "", err
	}
	if len(task.Containers) == 0 {
		return "", fmt.Errorf("task %s has no container", awssdk.ToString(task.TaskArn))
	}
	return strings.Join([]string{
		prefix,
		awssdk.ToString(task.Containers[0].Name),
		taskID(awssdk.ToString(task.TaskArn)),
	}, "/"), nil
}

// readStream returns the stream's events since the given time, or all for
// the zero time, one line per event.
func (r *fargateRunner) readStream(ctx context.Context, stream string, since time.Time) ([]byte, error) {
	var start *int64
	if !since.IsZero() {
		start = awssdk.Int64(since.UnixMilli())
	}
	var (
		buf   strings.Builder
		token *string
	)
	for {
		out, err := r.logs.GetLogEvents(ctx, &cloudwatchlogs.GetLogEventsInput{
			LogGroupName:  awssdk.String(r.cfg.logGroup),
			LogStreamName: awssdk.String(stream),
			StartFromHead: awssdk.Bool(true),
			StartTime:     start,
			NextToken:     token,
		})
		if err != nil {
			return nil, fmt.Errorf("get log events %q: %w", stream, err)
		}
		for _, e := range out.Events {
			buf.WriteString(awssdk.ToString(e.Message))
			buf.WriteByte('\n')
		}
		// A repeated token means the end of the stream.
		if len(out.Events) == 0 || (token != nil && awssdk.ToString(out.NextForwardToken) == awssdk.ToString(token)) {
			return []byte(buf.String()), nil
		}
		token = out.NextForwardToken
	}
}

// taskID is the last segment of a task ARN, which is what names the log stream.
func taskID(arn string) string {
	parts := strings.Split(arn, "/")
	return parts[len(parts)-1]
}

func exitCode(task *ecstypes.Task) int32 {
	if len(task.Containers) == 0 || task.Containers[0].ExitCode == nil {
		return 0
	}
	return *task.Containers[0].ExitCode
}

func stopReason(task *ecstypes.Task) string {
	reason := awssdk.ToString(task.StoppedReason)
	if len(task.Containers) > 0 {
		if c := awssdk.ToString(task.Containers[0].Reason); c != "" {
			reason += ": " + c
		}
	}
	return reason
}

// isMissing reports whether the resource is gone, which a second Stop finds.
func isMissing(err error) bool {
	var notFound *ecstypes.ResourceNotFoundException
	var invalid *ecstypes.InvalidParameterException
	return err != nil && (errors.As(err, &notFound) || errors.As(err, &invalid) ||
		strings.Contains(err.Error(), "ResourceNotFoundException"))
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func splitNonEmpty(s, sep string) []string {
	var out []string
	for _, p := range strings.Split(s, sep) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
