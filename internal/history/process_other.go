//go:build !unix

package history

func isProcessAlive(pid int) bool {
	return false
}
