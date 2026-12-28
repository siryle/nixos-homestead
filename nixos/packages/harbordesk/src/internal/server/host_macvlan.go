package server

import (
	"context"
	"fmt"
	"os"

	"harbordesk/internal/stackpier"
	"harbordesk/internal/syshelper"
)

func (s *Server) macvlanParents(ctx context.Context) ([]stackpier.MacvlanParentInfo, error) {
	hm := s.hostMgr()
	if !hm.helper.SocketExists() {
		return nil, fmt.Errorf("未连接 harbordesk-syshelper，无法读取物理网卡信息")
	}
	var raw []syshelper.MacvlanParent
	if err := hm.helper.Call(ctx, "macvlan.parents", "harbordesk", nil, &raw); err != nil {
		return nil, err
	}
	out := make([]stackpier.MacvlanParentInfo, 0, len(raw))
	for _, p := range raw {
		out = append(out, stackpier.MacvlanParentInfo{
			Name:             p.Name,
			Driver:           p.Driver,
			MAC:              p.MAC,
			SpeedMbps:        p.SpeedMbps,
			State:            p.State,
			IPv4:             p.IPv4,
			Subnet:           p.Subnet,
			Gateway:          p.Gateway,
			SuggestedIPRange: p.SuggestedIPRange,
			DefaultRoute:     p.DefaultRoute,
			ShimName:         p.ShimName,
		})
	}
	return out, nil
}

func (s *Server) macvlanStatusMap(ctx context.Context) (map[string]stackpier.MacvlanHostInfo, error) {
	hm := s.hostMgr()
	if !hm.helper.SocketExists() {
		return map[string]stackpier.MacvlanHostInfo{}, nil
	}
	var st syshelper.MacvlanStatus
	if err := hm.helper.Call(ctx, "macvlan.status", "harbordesk", nil, &st); err != nil {
		return nil, err
	}
	out := make(map[string]stackpier.MacvlanHostInfo, len(st.Entries))
	for _, e := range st.Entries {
		out[e.NetworkName] = stackpier.MacvlanHostInfo{
			NetworkName:  e.NetworkName,
			Parent:       e.Parent,
			ShimName:     e.ShimName,
			Mode:         e.Mode,
			Subnet:       e.Subnet,
			Gateway:      e.Gateway,
			IPRange:      e.IPRange,
			RouteCIDR:    e.RouteCIDR,
			DynamicCIDRs: e.DynamicCIDRs,
			HostIP:       e.HostIP,
			HostAccess:   e.HostAccess,
		}
	}
	return out, nil
}

func (s *Server) macvlanSync(ctx context.Context, req stackpier.NetworkCreateRequest) (stackpier.MacvlanHostInfo, error) {
	hm := s.hostMgr()
	if !hm.helper.SocketExists() {
		return stackpier.MacvlanHostInfo{}, fmt.Errorf("未连接 harbordesk-syshelper，无法配置 macvlan 宿主机互通")
	}
	var entry syshelper.MacvlanEntry
	err := hm.helper.Call(ctx, "macvlan.sync", "harbordesk", syshelper.MacvlanSyncRequest{
		NetworkName: req.Name,
		Parent:      req.Parent,
		Mode:        req.Mode,
		Subnet:      req.Subnet,
		Gateway:     req.Gateway,
		IPRange:     req.IPRange,
		HostAccess:  req.HostAccess,
	}, &entry)
	if err != nil {
		return stackpier.MacvlanHostInfo{}, err
	}
	return stackpier.MacvlanHostInfo{
		NetworkName:  entry.NetworkName,
		Parent:       entry.Parent,
		ShimName:     entry.ShimName,
		Mode:         entry.Mode,
		Subnet:       entry.Subnet,
		Gateway:      entry.Gateway,
		IPRange:      entry.IPRange,
		RouteCIDR:    entry.RouteCIDR,
		DynamicCIDRs: entry.DynamicCIDRs,
		HostIP:       entry.HostIP,
		HostAccess:   entry.HostAccess,
	}, nil
}

func (s *Server) macvlanRemove(ctx context.Context, networkName string) error {
	hm := s.hostMgr()
	if hm == nil || hm.helper == nil || !hm.helper.SocketExists() {
		if os.Getenv("HD_RECOVERY") != "" {
			return fmt.Errorf("宿主机助手不可用，无法确认路由清理")
		}
		return nil
	}
	var removed syshelper.MacvlanEntry
	return hm.helper.Call(ctx, "macvlan.remove", "harbordesk", syshelper.MacvlanRemoveRequest{
		NetworkName: networkName,
	}, &removed)
}
