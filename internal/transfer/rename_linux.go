package transfer

import "golang.org/x/sys/unix"

// renameNew atomically renames oldName in directory oldDir to newName in
// newDir, and fails if newName exists.
func renameNew(oldDir int, oldName string, newDir int, newName string) error {
	return unix.Renameat2(oldDir, oldName, newDir, newName, unix.RENAME_NOREPLACE)
}
