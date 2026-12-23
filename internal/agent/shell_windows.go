package agent

// The shell commands run in, and its name in the tool's description for the model.
// PowerShell comes with every Windows; bash often does not.
var (
	shellName    = "PowerShell"
	shellProgram = "powershell.exe"
	shellArgs    = []string{"-NoProfile", "-NonInteractive", "-Command"}
)
