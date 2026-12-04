// Package subprocess runs an external tool on bytes held in memory.
package subprocess

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"refratia/backend/src/shared/profiling"
)

// RunOnFile writes input to a temporary file (named after pattern, as in
// os.CreateTemp), runs name with args(path) and returns its stdout. The
// command is timed by span. A failure carries the tool's stderr.
func RunOnFile(ctx context.Context, span *profiling.Span, input []byte, pattern, name string, args func(path string) []string) ([]byte, error) {
	path, err := writeTemp(input, pattern)
	if err != nil {
		span.End(err)
		return nil, err
	}
	defer os.Remove(path)

	command := exec.CommandContext(ctx, name, args(path)...)
	output, err := command.Output()
	span.EndCmd(command, err)
	if err != nil {
		var exitError *exec.ExitError
		if errors.As(err, &exitError) && len(exitError.Stderr) > 0 {
			return nil, fmt.Errorf("%s: %s", name, strings.TrimSpace(string(exitError.Stderr)))
		}
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return output, nil
}

func writeTemp(input []byte, pattern string) (string, error) {
	file, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", err
	}
	if _, err := file.Write(input); err != nil {
		file.Close()
		os.Remove(file.Name())
		return "", err
	}
	if err := file.Close(); err != nil {
		os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}
