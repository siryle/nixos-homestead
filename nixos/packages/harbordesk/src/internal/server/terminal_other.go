//go:build !linux

package server

import "errors"

type localPTY struct{}

func openLocalPTY(_, _ string, _, _ int) (*localPTY, string, error) {
	return nil, "", errors.New("本地交互终端仅支持 Linux 主机（Debian / NixOS 等），当前运行平台暂不支持")
}

func (p *localPTY) Read(_ []byte) (int, error)  { return 0, errors.New("unsupported") }
func (p *localPTY) Write(_ []byte) (int, error) { return 0, errors.New("unsupported") }
func (p *localPTY) Resize(_, _ int) error       { return nil }
func (p *localPTY) Close()                      {}
