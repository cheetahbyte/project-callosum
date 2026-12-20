//go:build !(darwin || linux)

package hosted

import (
	"errors"
	"net"
	"os"
)

func bindSocket(string) (net.Listener, *os.File, error) {
	return nil, nil, errors.New("hosted: the local host is supported only on darwin and linux")
}
