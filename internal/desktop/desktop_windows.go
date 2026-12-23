package desktop

const powershell = "powershell.exe"

// Notify is not available on Windows yet; callers print the message as well.
func Notify(title, body string) error { return nil }

// Trash moves files to the Recycle Bin.
func Trash(paths []string) error {
	for _, p := range paths {
		if err := run([]string{"PG_PATH=" + p}, powershell, "-NoProfile", "-NonInteractive", "-Command",
			`Add-Type -AssemblyName Microsoft.VisualBasic; [Microsoft.VisualBasic.FileIO.FileSystem]::DeleteFile($env:PG_PATH, 'OnlyErrorDialogs', 'SendToRecycleBin')`); err != nil {
			return err
		}
	}
	return nil
}
