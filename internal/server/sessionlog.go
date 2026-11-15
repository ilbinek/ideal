package server

import "os"

// openSessionLog creates the file that a server's or headless client's own
// output goes to. It is opened for appending, so every write lands at the end
// whoever else holds the file.
func openSessionLog(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
}