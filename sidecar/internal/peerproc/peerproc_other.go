//go:build !(darwin && cgo)

package peerproc

import "net"

func identify(net.IP, int, net.IP, int) (Info, error) { return Info{}, ErrUnknown }
