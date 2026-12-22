package data

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"
	"github.com/project-kessel/inventory-api/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

func TestCleanupFailedSpiceDBStartBoundedContext(t *testing.T) {
	requireSpiceDBIntegration(t)
	for _, scenario := range []string{"success", "termination-hook-error", "stop-hook-error", "stop-timeout", "already-removed"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			runtime, err := testcontainers.NewDockerClientWithOpts(ctx)
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, runtime.Close()) })
			cleanupErr := errors.New("intentional lifecycle hook failure")
			var stopBounded, removalBounded bool
			bounded := func(ctx context.Context) bool {
				deadline, ok := ctx.Deadline()
				return ok && ctx.Err() == nil && time.Until(deadline) <= 30*time.Second
			}
			// Real lifecycle hooks inject failures without replacing the runtime.
			// Stop failures prevent Terminate from reaching container removal.
			partial, startErr := testcontainers.Run(ctx, testutil.SpicedbImage+":"+testutil.SpicedbVersion,
				testcontainers.WithCmd("serve-testing", "--skip-release-check=true"),
				testcontainers.WithWaitStrategy(wait.ForLog("inventory-test-readiness-marker-never-emitted").WithStartupTimeout(100*time.Millisecond)),
				testcontainers.WithLifecycleHooks(testcontainers.ContainerLifecycleHooks{
					PreStops: []testcontainers.ContainerHook{func(ctx context.Context, ctr testcontainers.Container) error {
						stopBounded = bounded(ctx)
						switch scenario {
						case "stop-hook-error":
							return cleanupErr
						case "stop-timeout":
							<-ctx.Done()
							return ctx.Err()
						case "already-removed":
							_, err := runtime.ContainerRemove(ctx, ctr.GetContainerID(), client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
							return errors.Join(cleanupErr, err)
						}
						return nil
					}},
					PreTerminates: []testcontainers.ContainerHook{func(ctx context.Context, _ testcontainers.Container) error {
						removalBounded = bounded(ctx)
						if scenario == "termination-hook-error" {
							return cleanupErr
						}
						return nil
					}},
				}),
			)
			if partial != nil {
				id := partial.GetContainerID()
				t.Cleanup(func() {
					cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
					defer cleanupCancel()
					_, err := runtime.ContainerRemove(cleanupCtx, id, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
					if err != nil && !errdefs.IsNotFound(err) {
						t.Errorf("fallback removal of %s: %v", id, err)
					}
				})
			}
			require.Error(t, startErr)
			require.NotNil(t, partial)
			id := partial.GetContainerID()
			_, err = runtime.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
			require.NoError(t, err, "readiness failure must leave a real partial container")
			cancel() // Cleanup must not inherit the failed setup's context.

			err = cleanupFailedSpiceDBStart(partial, startErr)
			assert.ErrorIs(t, err, startErr)
			assert.True(t, stopBounded, "stop must use a fresh bounded context")
			if scenario == "success" || scenario == "termination-hook-error" {
				assert.True(t, removalBounded, "normal removal must use a fresh bounded context")
			}
			if scenario != "success" {
				if scenario == "stop-timeout" {
					assert.ErrorIs(t, err, context.DeadlineExceeded)
				} else {
					assert.ErrorIs(t, err, cleanupErr)
				}
				assert.ErrorContains(t, err, id)
			}
			assert.NotContains(t, err.Error(), "remove manually", "successful removal must not request manual cleanup")
			inspectCtx, inspectCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer inspectCancel()
			_, inspectErr := runtime.ContainerInspect(inspectCtx, id, client.ContainerInspectOptions{})
			assert.True(t, errdefs.IsNotFound(inspectErr), "independent runtime must confirm removal: %v", inspectErr)
		})
	}
}

func TestRequireSpiceDBIntegrationSkipsForSQLite(t *testing.T) {
	t.Setenv(testutil.TestDBBackendEnvVar, testutil.BackendSQLite)
	var skipped bool
	t.Run("SQLite", func(t *testing.T) {
		defer func() { skipped = t.Skipped() }()
		requireSpiceDBIntegration(t)
		t.Fatal("SQLite must exclude SpiceDB regardless of runtime availability")
	})
	assert.True(t, skipped)
}

func TestCleanupFailedSpiceDBStartWithoutContainer(t *testing.T) {
	startErr := errors.New("container creation failed")
	assert.ErrorIs(t, cleanupFailedSpiceDBStart(nil, startErr), startErr)
}

func TestCleanupFailedSpiceDBStartAfterReadinessTimeout(t *testing.T) {
	requireSpiceDBIntegration(t)

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	partial, startErr := testcontainers.Run(ctx, testutil.SpicedbImage+":"+testutil.SpicedbVersion,
		testcontainers.WithCmd("serve-testing", "--skip-release-check=true"),
		testcontainers.WithWaitStrategy(wait.ForLog("inventory-test-readiness-marker-never-emitted").WithStartupTimeout(100*time.Millisecond)),
	)
	if partial != nil {
		t.Cleanup(func() { assert.NoError(t, testcontainers.TerminateContainer(partial)) })
	}
	if !assert.Error(t, startErr) || !assert.NotNil(t, partial) {
		return
	}
	if _, err := partial.Inspect(ctx); !assert.NoError(t, err, "readiness failure must leave a partial container for this regression test") {
		return
	}

	err := cleanupFailedSpiceDBStart(partial, startErr)
	assert.ErrorIs(t, err, startErr)
	assert.EqualError(t, err, "could not start spicedb resource: "+startErr.Error())
	_, inspectErr := partial.Inspect(ctx)
	assert.Error(t, inspectErr, "partial startup container must have been removed")
}
