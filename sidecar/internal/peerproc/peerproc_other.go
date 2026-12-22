//go:build !(darwin && cgo)

package peerproc

func identify(clientPort, serverPort int) (Info, error) { return Info{}, ErrUnknown }
