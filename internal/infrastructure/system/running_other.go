//go:build !linux

package system

// Running lists the working folder of every process we can see, and the program
// it runs.
func (Machine) Running() []string { return inUse(listProcesses()) }
