//go:build !windows

package agent

// The shell commands run in, and its name in the tool's description for the model.
var (
	shellName    = "bash"
	shellProgram = "bash"
	shellArgs    = []string{"-c"}
)
