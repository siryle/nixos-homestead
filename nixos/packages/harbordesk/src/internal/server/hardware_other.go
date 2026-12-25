//go:build !linux

package server

import "context"

func collectHardware(_ context.Context) HardwareInfo {
	return HardwareInfo{}
}
