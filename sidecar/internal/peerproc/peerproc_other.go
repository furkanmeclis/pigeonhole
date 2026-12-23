//go:build !(darwin && cgo) && !windows

package peerproc

import "net"

func identify(net.IP, int, net.IP, int) (Info, error) { return Info{}, ErrUnknown }
