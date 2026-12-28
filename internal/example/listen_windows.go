package example

import (
	"net"
	"strings"

	"github.com/Microsoft/go-winio"
)

// Socket is where to listen, for the folder that has a socket elsewhere.
func Socket(path string) string {
	return `\\.\pipe\tpol-` + strings.NewReplacer(`\`, "-", ":", "").Replace(path)
}

// ListenAt makes the pipe the administrators', as the installed one is: so whoever runs this
// has to be one.
func ListenAt(socket string) (net.Listener, error) {
	return winio.ListenPipe(socket, &winio.PipeConfig{SecurityDescriptor: "O:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)"})
}
