//go:build !(darwin || linux)

package history

// History cannot be opened where its writer lock is unsupported.
type memoryDirectory struct{}

func openMemoryDirectory(string, bool) (memoryDirectory, error) {
	return memoryDirectory{}, errPlatform
}
func (memoryDirectory) close()                    {}
func (memoryDirectory) identity() (string, error) { return "", errPlatform }
func (memoryDirectory) note(Memory, bool) (memoryDirectory, string, error) {
	return memoryDirectory{}, "", errPlatform
}
func (memoryDirectory) publish(string, string) error { return errPlatform }
func (memoryDirectory) read(string) (string, error)  { return "", errPlatform }
func (memoryDirectory) checkRegular(string) error    { return errPlatform }
func (memoryDirectory) remove(string) error          { return errPlatform }
