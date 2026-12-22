package testlifecycle

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRun(t *testing.T) {
	for _, test := range []struct {
		name       string
		testCode   int
		cleanupErr error
		wantCode   int
	}{
		{name: "success"},
		{name: "test failure", testCode: 2, wantCode: 2},
		{name: "cleanup failure", cleanupErr: errors.New("cannot stop container"), wantCode: 1},
		{name: "preserve test failure", testCode: 2, cleanupErr: errors.New("cannot stop container"), wantCode: 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			var calls []string
			code := run(func() int {
				calls = append(calls, "tests")
				return test.testCode
			}, &output,
				func() error {
					calls = append(calls, "first cleanup")
					return test.cleanupErr
				},
				func() error {
					calls = append(calls, "second cleanup")
					return test.cleanupErr
				},
			)
			require.Equal(t, test.wantCode, code)
			require.Equal(t, []string{"tests", "first cleanup", "second cleanup"}, calls)
			if test.cleanupErr == nil {
				require.Empty(t, output.String())
			} else {
				require.Equal(t, 2, strings.Count(output.String(), test.cleanupErr.Error()))
			}
		})
	}
}

func TestRunWithoutCleanups(t *testing.T) {
	var output bytes.Buffer
	require.Zero(t, run(func() int { return 0 }, &output))
	require.Empty(t, output.String())
}
