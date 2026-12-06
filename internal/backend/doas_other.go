//go:build !linux

package backend

import "context"

func runDoasWithPTY(ctx context.Context, env []string, _ string, name string, args ...string) (stdout, stderr string, exitCode int, err error) {
	return RunLocaleCmd(ctx, env, "doas", append([]string{"-n", name}, args...)...)
}
