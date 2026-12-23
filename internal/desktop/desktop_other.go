//go:build !linux && !darwin && !windows

package desktop

import "errors"

func Notify(title, body string) error {
	return errors.New("notifications are not available on this system")
}
func Trash(paths []string) error {
	return errors.New("the trash is not available on this system; delete permanently instead")
}
