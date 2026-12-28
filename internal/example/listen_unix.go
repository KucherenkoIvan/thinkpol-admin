//go:build unix

package example

import "net"

// Socket is where to listen, in a folder that is there.
func Socket(path string) string { return path }

func ListenAt(socket string) (net.Listener, error) { return net.Listen("unix", socket) }
