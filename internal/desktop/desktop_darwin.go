package desktop

// Notify shows a notification in the macOS Notification Centre.
func Notify(title, body string) error {
	return run([]string{"PG_TITLE=" + title, "PG_BODY=" + body}, "osascript",
		"-e", `display notification (system attribute "PG_BODY") with title (system attribute "PG_TITLE")`)
}

// Trash moves files to the Finder's trash, one at a time.
func Trash(paths []string) error {
	for _, p := range paths {
		if err := run([]string{"PG_PATH=" + p}, "osascript",
			"-e", `tell application "Finder" to delete (POSIX file (system attribute "PG_PATH") as alias)`); err != nil {
			return err
		}
	}
	return nil
}
