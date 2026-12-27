package syshelper

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (s *Service) sleepPolicies() (map[string]int, error) {
	m := map[string]int{}
	b, e := os.ReadFile(filepath.Join(s.cfg.StateDir, "standby.json"))
	if os.IsNotExist(e) {
		return m, nil
	}
	if e != nil {
		return nil, e
	}
	if json.Unmarshal(b, &m) != nil || m == nil {
		return nil, errors.New("休眠配置损坏")
	}
	return m, nil
}
func sleepCode(m int) (string, error) {
	switch m {
	case 0, 5, 10, 15, 20:
		return strconv.Itoa(m * 12), nil
	case 30, 60, 120:
		return strconv.Itoa(240 + m/30), nil
	}
	return "", errors.New("不支持的休眠时间")
}
func applySleep(ctx context.Context, device string, minutes int) error {
	code, e := sleepCode(minutes)
	if e != nil {
		return e
	}
	if ValidateBlockDevicePath(device) != nil || !strings.HasPrefix(device, "/dev/sd") {
		return errors.New("仅支持 ATA 机械盘")
	}
	_, e = runTool(ctx, 8*time.Second, "hdparm", "-S", code, device)
	return e
}
func (s *Service) changeSleep(ctx context.Context, device, serial string, minutes int) error {
	m, e := s.sleepPolicies()
	if e != nil {
		return e
	}
	ov, e := s.disksOverview(ctx)
	if e != nil {
		return e
	}
	for _, d := range ov.Disks {
		if d.Path == device && d.Serial == serial && serial != "" && d.Kind == "HDD" {
			if e = applySleep(ctx, device, minutes); e != nil {
				return e
			}
			s.invalidateDisksCache()
			m[serial] = minutes
			b, _ := json.Marshal(m)
			return atomicWriteFile(filepath.Join(s.cfg.StateDir, "standby.json"), b, 0600)
		}
	}
	return errors.New("未找到序列号匹配的机械盘")
}
func (s *Service) restoreSleep(ctx context.Context) {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	m, e := s.sleepPolicies()
	if e != nil || len(m) == 0 {
		return
	}
	ov, e := s.disksOverview(ctx)
	if e != nil {
		return
	}
	for _, d := range ov.Disks {
		if v, ok := m[d.Serial]; ok && d.Serial != "" && d.Kind == "HDD" {
			if err := applySleep(ctx, d.Path, v); err != nil {
				log.Printf("standby %s: %v", d.Path, err)
			}
		}
	}
}
