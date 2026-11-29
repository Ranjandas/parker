//go:build !linux

package supervisor

import (
	"errors"

	"github.com/Ranjandas/parker/internal/netsetup"
)

// Nodes need Linux; see nodens_linux.go.

func startInit(nsPath, node, dir string) (int, error) { return 0, errors.New("needs Linux") }

// NodeInit finds a node's init; there is none off Linux.
func NodeInit(nsPath string) int { return 0 }

// InNode runs fn in the node's network namespace.
func InNode(labName, node string, fn func() error) error {
	return inNetns(netsetup.NetnsPath(labName, node), fn)
}
