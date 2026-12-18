package relationstest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"
	"github.com/project-kessel/inventory-api/internal/testutil"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
)

func TestSharedSpiceDBCleanup(t *testing.T) {
	const (
		childEnv       = "INVENTORY_TEST_SPICEDB_CLEANUP_CHILD"
		idFileEnv      = "INVENTORY_TEST_SPICEDB_CLEANUP_ID_FILE"
		failureMessage = "deliberate failure to exercise TestMain cleanup"
	)
	if testutil.TestDBBackend() == testutil.BackendSQLite {
		t.Skip("SpiceDB cleanup tests are explicitly disabled with TEST_DB=sqlite")
	}
	if mode := os.Getenv(childEnv); mode != "" {
		require.Contains(t, []string{"success", "failure"}, mode)
		require.Equal(t, "true", os.Getenv("TESTCONTAINERS_RYUK_DISABLED"))
		New(t)
		shared.Lock()
		containerID := shared.container.GetContainerID()
		shared.Unlock()
		require.NoError(t, os.WriteFile(os.Getenv(idFileEnv), []byte(containerID), 0600))
		if mode == "failure" {
			t.Fatal(failureMessage)
		}
		return
	}

	require.NoError(t, containerRuntimeHealth(), "cleanup regression requires a running Docker or Podman runtime")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	runtime, err := testcontainers.NewDockerClientWithOpts(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, runtime.Close()) })

	for _, mode := range []string{"success", "failure"} {
		t.Run(mode, func(t *testing.T) {
			idFile := filepath.Join(t.TempDir(), "container-id")
			// Register before starting the child so a timeout or assertion failure
			// still removes only the container recorded by this isolated run.
			t.Cleanup(func() {
				contents, err := os.ReadFile(idFile)
				if os.IsNotExist(err) {
					return // The main assertion reports children that never record an ID.
				}
				require.NoError(t, err, "read owned child container ID for emergency cleanup")
				containerID := strings.TrimSpace(string(contents))
				require.Regexp(t, `^[a-f0-9]{64}$`, containerID, "only remove an exact owned container ID")
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				_, err = runtime.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{})
				if errdefs.IsNotFound(err) {
					return
				}
				if err != nil {
					t.Errorf("inspect owned child container %s during emergency cleanup: %v", containerID, err)
				} else {
					t.Errorf("child leaked SpiceDB container %s; force removing it", containerID)
				}
				cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cleanupCancel()
				_, err = runtime.ContainerRemove(cleanupCtx, containerID, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
				if err != nil && !errdefs.IsNotFound(err) {
					t.Errorf("force remove owned child container %s: %v", containerID, err)
				}
			})

			t.Setenv(childEnv, mode)
			t.Setenv(idFileEnv, idFile)
			t.Setenv("TESTCONTAINERS_RYUK_DISABLED", "true")
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSharedSpiceDBCleanup$", "-test.v", "-test.timeout=4m30s")
			output, err := command.CombinedOutput()
			require.NoError(t, ctx.Err(), "child timed out:\n%s", output)
			if mode == "success" {
				require.NoError(t, err, "successful child must exit zero:\n%s", output)
			} else {
				var exitError *exec.ExitError
				require.ErrorAs(t, err, &exitError, "failing child must exit nonzero:\n%s", output)
				require.Greater(t, exitError.ExitCode(), 0, "child must exit normally, not from a signal:\n%s", output)
				require.Contains(t, string(output), failureMessage)
			}
			contents, err := os.ReadFile(idFile)
			require.NoError(t, err, "child must record its owned container ID:\n%s", output)
			containerID := strings.TrimSpace(string(contents))
			require.Regexp(t, `^[a-f0-9]{64}$`, containerID)
			inspectCtx, inspectCancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer inspectCancel()
			_, err = runtime.ContainerInspect(inspectCtx, containerID, client.ContainerInspectOptions{})
			require.True(t, errdefs.IsNotFound(err), "TestMain must remove child container %s before exit; inspect error: %v\n%s", containerID, err, output)
		})
	}
}
