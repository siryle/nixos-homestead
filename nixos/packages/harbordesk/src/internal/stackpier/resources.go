package stackpier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/distribution/reference"
)

func (a *App) resourceRoutes() {
	a.handle("GET /api/containers/{id}/{view}", a.containerView)
	a.handle("POST /api/containers/{id}/{action}", a.containerAction)
	a.handle("POST /api/images/pull", a.pullImage)
	a.handle("POST /api/images/push", a.pushImage)
	a.handle("POST /api/images/prune", a.pruneImages)
	a.handle("POST /api/images/remove", a.removeImage)
	a.handle("POST /api/resources/{kind}", a.createResource)
	a.handle("POST /api/resources/{kind}/remove", a.removeResource)
	a.handle("GET /api/networks/parents", a.networkParents)
	a.handle("GET /api/volumes/prune", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		names, err := a.unusedVolumeNames(r.Context())
		return map[string]any{"names": names}, err
	})
	a.handle("POST /api/volumes/prune", a.pruneVolumes)
}
func (a *App) containerView(_ http.ResponseWriter, r *http.Request) (any, error) {
	id, view := r.PathValue("id"), r.PathValue("view")
	if err := assertResource(id); err != nil {
		return nil, err
	}
	if view != "logs" && view != "inspect" {
		return nil, bad("不支持的查看方式")
	}
	var output string
	if a.opts.Demo {
		a.mu.Lock()
		idx := slices.IndexFunc(a.db.Demo.Containers, func(c Container) bool { return c.ID == id })
		if idx < 0 {
			a.mu.Unlock()
			return nil, fail("容器不存在", 404)
		}
		c := a.db.Demo.Containers[idx]
		a.mu.Unlock()
		if view == "inspect" {
			b, err := json.MarshalIndent(c, "", "  ")
			if err != nil {
				return nil, err
			}
			output = string(b)
		} else {
			output = fmt.Sprintf("%s [info] Container %s\n%s [info] Loading application configuration\n%s [info] Connected to database\n%s [info] Server started successfully\n%s [info] Health check passed\n\n演示日志 · 真实部署后显示 Docker 日志。", now(), c.Name, now(), now(), now(), now())
		}
	} else if a.engine.api != nil {
		var err error
		if view == "logs" {
			output, err = a.engine.api.containerLogs(r.Context(), id, 300)
		} else {
			output, err = a.engine.api.containerInspectPretty(r.Context(), id)
		}
		if err != nil {
			return nil, err
		}
	} else {
		args := []string{"inspect", id}
		if view == "logs" {
			args = []string{"logs", "--tail", "300", "--timestamps", id}
		}
		var combined strings.Builder
		var err error
		output, err = a.engine.exec(r.Context(), args, RunOptions{FullOutput: view == "inspect", OnOutput: func(chunk string) {
			combined.WriteString(chunk)
			if combined.Len() > 4000000 {
				tail := trimTail(combined.String(), 4000000)
				combined.Reset()
				combined.WriteString(tail)
			}
		}})
		if err != nil {
			return nil, err
		}
		if view == "logs" {
			output = combined.String()
		}
	}
	return map[string]string{"output": output}, nil
}
func (a *App) containerAction(_ http.ResponseWriter, r *http.Request) (any, error) {
	id, action := r.PathValue("id"), r.PathValue("action")
	if err := assertResource(id); err != nil {
		return nil, err
	}
	if !slices.Contains([]string{"start", "stop", "restart", "pause", "unpause", "remove", "exec", "update"}, action) {
		return nil, bad("不支持的容器操作")
	}
	var input struct {
		Confirm string `json:"confirm"`
		Command string `json:"command"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	if action == "update" {
		state, err := a.snapshot(r.Context())
		if err != nil {
			return nil, err
		}
		index := slices.IndexFunc(state.Containers, func(c Container) bool { return c.ID == id })
		if index < 0 {
			return nil, fail("容器不存在", 404)
		}
		container := state.Containers[index]
		stackIndex := slices.IndexFunc(state.Stacks, func(s Stack) bool { return s.Name == container.Stack })
		if stackIndex < 0 || (!state.Stacks[stackIndex].Managed && !state.Stacks[stackIndex].CanUpdate) || state.Stacks[stackIndex].UpdateError != "" {
			return nil, bad("此容器需要可访问原始 Compose 配置的应用栈，独立容器无法重新部署整个应用栈")
		}
		if container.Service == "" {
			return nil, bad("容器缺少 Compose 服务标签，无法单独更新镜像")
		}
		stack := state.Stacks[stackIndex]
		task, err := a.submitKeyedTask("stack:"+stack.Name, "更新容器镜像 · "+container.Name, func(ctx context.Context, out func(string)) error {
			return a.upgradeStackImages(ctx, out, stack, container.ID, nil, nil, nil)
		}, true)
		return result(202, task), err
	}
	if (action == "remove" || action == "stop") && input.Confirm != id {
		return nil, bad("请确认容器操作")
	}
	cmd := action
	if action == "remove" {
		cmd = "rm"
	}
	args := []string{cmd, id}
	if action == "exec" {
		parsed, err := parseExecArgs(input.Command)
		if err != nil {
			return nil, err
		}
		args = append([]string{"exec", id}, parsed...)
	}
	t, err := a.submitKeyedTask("container:"+id, "容器 "+action+" · "+id[:min(24, len(id))], func(ctx context.Context, out func(string)) error {
		if !a.opts.Demo {
			if a.engine.api != nil && action != "exec" {
				return a.engine.api.containerLifecycle(ctx, id, action)
			}
			_, err := a.engine.exec(ctx, args, RunOptions{OnOutput: out})
			return err
		}
		if action == "exec" {
			out("演示输出：命令已模拟执行。\n")
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		idx := slices.IndexFunc(a.db.Demo.Containers, func(c Container) bool { return c.ID == id })
		if idx < 0 {
			return errors.New("容器不存在")
		}
		c := &a.db.Demo.Containers[idx]
		name := c.Stack
		if action == "remove" {
			if c.State == "running" {
				return errors.New("请先停止容器再移除")
			}
			a.db.Demo.Containers = slices.Delete(a.db.Demo.Containers, idx, idx+1)
		} else if action != "exec" {
			c.State = "running"
			if action == "stop" {
				c.State = "exited"
			}
			if action == "pause" {
				c.State = "paused"
			}
			c.Status = c.State
		}
		a.syncDemoStackLocked(name)
		return nil
	}, true)
	return result(202, t), err
}
func normalizeImageRef(ref string) string {
	trimmed := strings.TrimSpace(ref)
	if named, err := reference.ParseNormalizedNamed(trimmed); err == nil {
		return reference.TagNameOnly(named).String()
	}
	return trimmed
}

func imageTaskKey(ref string) string {
	return "image:" + normalizeImageRef(ref)
}

func (a *App) pullImage(_ http.ResponseWriter, r *http.Request) (any, error) {
	var input struct {
		Image string `json:"image"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	if err := assertResource(input.Image); err != nil {
		return nil, err
	}
	t, err := a.submitKeyedTask(imageTaskKey(input.Image), "拉取镜像 · "+input.Image, func(ctx context.Context, out func(string)) error {
		if !a.opts.Demo {
			_, err := a.engine.exec(ctx, []string{"pull", input.Image}, RunOptions{OnOutput: out, Timeout: 15 * time.Minute})
			return err
		}
		image := input.Image
		index := strings.LastIndex(image, ":")
		repository, tag := image, "latest"
		if index > strings.LastIndex(image, "/") {
			repository, tag = image[:index], image[index+1:]
		}
		a.mu.Lock()
		a.db.Demo.Images = append(a.db.Demo.Images, Image{"sha256:" + randomID(16), repository, tag, 32 * 1024 * 1024, now(), false})
		a.mu.Unlock()
		out("演示镜像已添加。\n")
		return nil
	}, true)
	return result(202, t), err
}
func isImageNotFoundErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such image") || strings.Contains(msg, "no such object") || strings.Contains(msg, "not found") || strings.Contains(msg, "status 404")
}
func imageIDMatches(actual, expected string) bool {
	a := strings.TrimSpace(actual)
	e := strings.TrimSpace(expected)
	if a == "" || e == "" {
		return false
	}
	if a == e {
		return true
	}
	return strings.TrimPrefix(a, "sha256:") == strings.TrimPrefix(e, "sha256:")
}
func hasNamedRepoTag(tags []string) bool {
	for _, tag := range tags {
		trimmed := strings.TrimSpace(tag)
		if trimmed != "" && trimmed != "<none>:<none>" {
			return true
		}
	}
	return false
}
func hasOtherNamedRepoTag(tags []string, exclude string) bool {
	ex := normalizeImageRef(exclude)
	for _, tag := range tags {
		trimmed := strings.TrimSpace(tag)
		if trimmed == "" || trimmed == "<none>:<none>" {
			continue
		}
		if normalizeImageRef(trimmed) != ex {
			return true
		}
	}
	return false
}
func (a *App) inspectLocalImage(ctx context.Context, ref string) (localImageInfo, bool, error) {
	if a.engine.api != nil {
		info, err := a.engine.api.inspectImage(ctx, ref)
		if err != nil {
			if isImageNotFoundErr(err) {
				return localImageInfo{}, false, nil
			}
			return localImageInfo{}, false, err
		}
		return info, true, nil
	}
	text, err := a.engine.exec(ctx, []string{"image", "inspect", ref}, RunOptions{FullOutput: true, Timeout: 10 * time.Second})
	if err != nil {
		if isImageNotFoundErr(err) {
			return localImageInfo{}, false, nil
		}
		return localImageInfo{}, false, err
	}
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "[") {
		var items []localImageInfo
		if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
			return localImageInfo{}, false, err
		}
		if len(items) == 0 {
			return localImageInfo{}, false, nil
		}
		return items[0], true, nil
	}
	if strings.HasPrefix(trimmed, "{") {
		var item localImageInfo
		if err := json.Unmarshal([]byte(trimmed), &item); err != nil {
			return localImageInfo{}, false, err
		}
		return item, true, nil
	}
	return localImageInfo{}, false, nil
}
func (a *App) pushImage(_ http.ResponseWriter, r *http.Request) (any, error) {
	var input struct {
		SourceID         string `json:"sourceId"`
		SourceRepository string `json:"sourceRepository"`
		SourceTag        string `json:"sourceTag"`
		Server           string `json:"server"`
		Namespace        string `json:"namespace"`
		Repository       string `json:"repository"`
		Tag              string `json:"tag"`
		CleanupTempTag   bool   `json:"cleanupTempTag"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	sourceDisplayRef, err := imageRef(input.SourceID, input.SourceRepository, input.SourceTag)
	if err != nil {
		return nil, err
	}
	sourceID := strings.TrimSpace(input.SourceID)
	untaggedInput := input.SourceRepository == "<none>" || input.SourceTag == "<none>"
	cleanupTempTag := input.CleanupTempTag
	targetRef, err := buildPushTargetRef(input.Server, input.Namespace, input.Repository, input.Tag)
	if err != nil {
		return nil, err
	}
	t, err := a.submitKeyedTask(imageTaskKey(targetRef), "推送镜像 · "+targetRef, func(ctx context.Context, out func(string)) (taskErr error) {
		if a.opts.Demo {
			if targetRef != sourceDisplayRef {
				out("$ docker tag " + sourceID + " " + targetRef + "\n")
			}
			out("$ docker push " + targetRef + "\n")
			out("演示模式：已模拟镜像打标与推送流程，未向真实镜像仓库上传数据。\n")
			if cleanupTempTag && targetRef != sourceDisplayRef {
				if untaggedInput {
					out("提示：源镜像无本地标签，为避免删除原镜像已跳过自动清理，保留本地标签：" + targetRef + "\n")
				} else {
					out("演示模式：已跳过临时本地标签清理模拟。\n")
				}
			}
			return nil
		}
		sourceInfo, sourceExists, inspectErr := a.inspectLocalImage(ctx, sourceID)
		if inspectErr != nil {
			return inspectErr
		}
		if !sourceExists {
			return fmt.Errorf("源镜像 %s 不存在，请刷新镜像列表后重试", sourceID)
		}
		expectedSourceID := sourceInfo.ID
		if expectedSourceID == "" {
			expectedSourceID = sourceID
		}
		isUntaggedSource := untaggedInput || (sourceInfo.RepoTags != nil && !hasNamedRepoTag(sourceInfo.RepoTags))
		prevTargetInfo, targetExisted, targetInspectErr := a.inspectLocalImage(ctx, targetRef)
		if targetInspectErr != nil {
			return targetInspectErr
		}
		createdTempTag := false
		overwroteTargetID := ""
		defer func() {
			restore := overwroteTargetID != "" && taskErr != nil
			cleanup := createdTempTag && cleanupTempTag
			if !restore && !cleanup {
				return
			}
			cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if cleanup {
				info, ok, err := a.inspectLocalImage(cleanCtx, sourceID)
				if isUntaggedSource || err != nil || !ok || !hasOtherNamedRepoTag(info.RepoTags, targetRef) {
					out("提示：无法确认源镜像有其他本地标签，为避免删除原镜像已跳过自动清理，保留本地标签：" + targetRef + "\n")
					return
				}
			}
			info, exists, err := a.inspectLocalImage(cleanCtx, targetRef)
			if err != nil || !exists || !imageIDMatches(info.ID, expectedSourceID) {
				out("提示：目标标签已变化或无法确认，已跳过自动清理与恢复：" + targetRef + "\n")
				return
			}
			if restore {
				if _, restoreErr := a.engine.exec(cleanCtx, []string{"tag", overwroteTargetID, targetRef}, RunOptions{Timeout: 30 * time.Second}); restoreErr != nil {
					out("提示：推送失败后恢复原有本地标签指向失败（" + restoreErr.Error() + "），当前标签为：" + targetRef + "\n")
				} else {
					out("推送失败，已恢复原有本地标签指向：" + targetRef + "\n")
				}
				return
			}
			if _, rmErr := a.engine.exec(cleanCtx, []string{"image", "rm", targetRef}, RunOptions{Timeout: 30 * time.Second}); rmErr != nil {
				out("提示：临时本地标签未能自动清理（" + rmErr.Error() + "），可稍后手动移除。\n")
			} else {
				out("已清理临时本地标签：" + targetRef + "\n")
			}
		}()
		if !targetExisted || !imageIDMatches(prevTargetInfo.ID, expectedSourceID) {
			out("$ docker tag " + sourceID + " " + targetRef + "\n")
			if _, tagErr := a.engine.exec(ctx, []string{"tag", sourceID, targetRef}, RunOptions{OnOutput: out, Timeout: 30 * time.Second}); tagErr != nil {
				return tagErr
			}
			if !targetExisted {
				createdTempTag = true
			} else if prevTargetInfo.ID != "" {
				overwroteTargetID = prevTargetInfo.ID
			}
		}
		out("$ docker push " + targetRef + "\n")
		_, taskErr = a.engine.exec(ctx, []string{"push", targetRef}, RunOptions{OnOutput: out, Timeout: 15 * time.Minute})
		return taskErr
	}, true)
	return result(202, t), err
}
func (a *App) pruneImages(_ http.ResponseWriter, r *http.Request) (any, error) {
	var input struct {
		Confirm string `json:"confirm"`
		All     bool   `json:"all"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	if input.Confirm != "PRUNE" {
		return nil, bad("请确认清理未使用镜像")
	}
	t, err := a.submitKeyedTask("image-prune", "清理未使用镜像", func(ctx context.Context, out func(string)) error {
		if !a.opts.Demo {
			if a.engine.api != nil {
				summary, err := a.engine.api.pruneImages(ctx, input.All)
				if summary != "" {
					out(summary)
				}
				return err
			}
			args := []string{"image", "prune", "-f"}
			if input.All {
				args = append(args, "-a")
			}
			_, err := a.engine.exec(ctx, args, RunOptions{OnOutput: out})
			return err
		}
		a.mu.Lock()
		before := len(a.db.Demo.Images)
		a.db.Demo.Images = slices.DeleteFunc(a.db.Demo.Images, func(i Image) bool { return !i.InUse && (input.All || i.Repository == "<none>") })
		removed := before - len(a.db.Demo.Images)
		a.mu.Unlock()
		out(fmt.Sprintf("已清理 %d 个演示镜像。\n", removed))
		return nil
	}, true)
	return result(202, t), err
}
func imageRef(id, repository, tag string) (string, error) {
	if err := assertResource(id); err != nil {
		return "", err
	}
	if repository == "<none>" || tag == "<none>" {
		return id, nil
	}
	ref := repository + ":" + tag
	if err := assertResource(ref); err != nil {
		return "", err
	}
	return ref, nil
}
func (a *App) removeImage(_ http.ResponseWriter, r *http.Request) (any, error) {
	var input struct {
		ID         string `json:"id"`
		Repository string `json:"repository"`
		Tag        string `json:"tag"`
		Confirm    string `json:"confirm"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	ref, err := imageRef(input.ID, input.Repository, input.Tag)
	if err != nil {
		return nil, err
	}
	if input.Confirm != input.ID {
		return nil, bad("请确认要删除的镜像")
	}
	t, err := a.submitKeyedTask(imageTaskKey(ref), "删除镜像 · "+ref, func(ctx context.Context, out func(string)) error {
		if !a.opts.Demo {
			if ref != input.ID {
				info, exists, inspectErr := a.inspectLocalImage(ctx, ref)
				if inspectErr != nil {
					return inspectErr
				}
				if !exists {
					return fmt.Errorf("镜像标签 %s 已不存在，请刷新列表后重试", ref)
				}
				if !imageIDMatches(info.ID, input.ID) {
					return fmt.Errorf("镜像标签 %s 已指向其他版本（当前 %s，确认 %s），请刷新镜像列表后重新确认", ref, info.ID, input.ID)
				}
			}
			if a.engine.api != nil {
				summary, err := a.engine.api.removeImage(ctx, ref)
				if summary != "" {
					out(summary + "\n")
				}
				return err
			}
			_, err := a.engine.exec(ctx, []string{"image", "rm", ref}, RunOptions{OnOutput: out})
			return err
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		match := func(i Image) bool {
			return i.ID == input.ID && i.Repository == input.Repository && i.Tag == input.Tag
		}
		if slices.ContainsFunc(a.db.Demo.Images, func(i Image) bool { return match(i) && i.InUse }) {
			return errors.New("镜像正在使用，无法删除")
		}
		a.db.Demo.Images = slices.DeleteFunc(a.db.Demo.Images, match)
		return nil
	}, true)
	return result(202, t), err
}
func (a *App) networkParents(_ http.ResponseWriter, r *http.Request) (any, error) {
	if a.opts.Demo {
		return []MacvlanParentInfo{
			{
				Name:             "eno1",
				Driver:           "igc",
				MAC:              "84:47:09:86:b9:07",
				SpeedMbps:        2500,
				State:            "UP",
				IPv4:             "10.10.10.10",
				Subnet:           "10.10.10.0/24",
				Gateway:          "10.10.10.254",
				SuggestedIPRange: "10.10.10.192/27",
				DefaultRoute:     true,
				ShimName:         "shim-eno1",
			},
		}, nil
	}
	if a.opts.MacvlanParents == nil {
		return []MacvlanParentInfo{}, nil
	}
	return a.opts.MacvlanParents(r.Context())
}

func validateMacvlanCreateInput(req *NetworkCreateRequest, hostIP string) error {
	parent := strings.TrimSpace(req.Parent)
	if parent == "" || len(parent) > 15 || strings.ContainsAny(parent, " /\\:@\r\n\x00") {
		return bad("请选择有效的父网卡")
	}
	if parent == "lo" || parent == "docker0" || strings.HasPrefix(parent, "br-") || strings.HasPrefix(parent, "veth") || strings.HasPrefix(parent, "shim-") || strings.HasPrefix(parent, "hdmv-") {
		return bad("所选网卡不能用于创建 macvlan 网络")
	}
	sub, err := netip.ParsePrefix(strings.TrimSpace(req.Subnet))
	if err != nil || !sub.Addr().Is4() || sub.Bits() < 8 || sub.Bits() > 30 {
		return bad("请输入有效的 IPv4 子网 CIDR（例如 10.10.10.0/24）")
	}
	sub = sub.Masked()
	req.Subnet = sub.String()
	req.Parent = parent
	var gwAddr netip.Addr
	if rawGW := strings.TrimSpace(req.Gateway); rawGW != "" {
		a, err := netip.ParseAddr(rawGW)
		if err != nil || !a.Is4() {
			return bad("请输入有效的 IPv4 网关地址")
		}
		if !sub.Contains(a) {
			return bad("网关地址必须位于子网内")
		}
		gwAddr = a
		req.Gateway = a.String()
	}
	rawMode := strings.ToLower(strings.TrimSpace(req.Mode))
	if rawMode != "" && rawMode != "range" && rawMode != "dynamic" {
		return bad("不支持的 macvlan 地址模式（仅支持 range 或 dynamic）")
	}
	rawRange := strings.TrimSpace(req.IPRange)
	if rawMode == "" {
		rawMode = "dynamic"
		if rawRange != "" {
			rawMode = "range"
		}
	}
	req.Mode = rawMode

	aux := map[string]string{}
	// Docker IPAM already reserves req.Gateway; adding it to AuxAddress fails with "Address already in use".
	if hostIP != "" {
		if ha, err := netip.ParseAddr(hostIP); err == nil && ha.Is4() && sub.Contains(ha) && (!gwAddr.IsValid() || ha != gwAddr) {
			aux["host"] = ha.String()
		}
	}

	if req.HostAccess && aux["host"] == "" {
		return bad("启用宿主机互通需要父网卡在所选子网中具有独立 IPv4 地址")
	}
	if rawMode == "dynamic" {
		// Block accidental auto-allocation by pinning Docker's IPAM pool to a single reserved /32,
		// while allowing explicit --ip / ipv4_address anywhere in the subnet.
		if _, hasHostAux := aux["host"]; hasHostAux {
			req.IPRange = aux["host"] + "/32"
		} else if gwAddr.IsValid() {
			req.IPRange = gwAddr.String() + "/32"
		} else {
			return bad("手动 IP 模式必须提供子网内的网关或父网卡地址，以禁止自动分配")
		}
		req.AuxAddress = aux
		return nil
	}

	if rawRange == "" {
		return bad("固定范围模式必须指定容器 IP 范围（CIDR），且不能包含网关和宿主机 IP")
	}
	rng, err := netip.ParsePrefix(rawRange)
	if err != nil || !rng.Addr().Is4() || rng.Bits() > 31 {
		return bad("容器 IP 范围须为有效的 IPv4 CIDR（例如 10.10.10.64/27）")
	}
	rng = rng.Masked()
	if !sub.Contains(rng.Addr()) || sub.Bits() > rng.Bits() {
		return bad("容器 IP 范围必须完全位于子网内")
	}
	if req.HostAccess && rng == sub {
		return bad("启用宿主机互通时，容器 IP 范围不能等于整个子网")
	}
	if gwAddr.IsValid() && rng.Contains(gwAddr) {
		return bad("容器 IP 范围不能包含网关地址 " + gwAddr.String())
	}
	if hostIP != "" {
		if ha, err := netip.ParseAddr(hostIP); err == nil && ha.Is4() && rng.Contains(ha) {
			return bad("容器 IP 范围不能包含宿主机 IP " + ha.String())
		}
	}
	req.IPRange = rng.String()
	req.AuxAddress = aux
	return nil
}

func macvlanCreateCLIArgs(req NetworkCreateRequest) []string {
	args := []string{"network", "create", "--driver", "macvlan", "-o", "parent=" + req.Parent}
	if req.Subnet != "" {
		args = append(args, "--subnet", req.Subnet)
	}
	if req.Gateway != "" {
		args = append(args, "--gateway", req.Gateway)
	}
	if req.IPRange != "" {
		args = append(args, "--ip-range", req.IPRange)
	}
	keys := make([]string, 0, len(req.AuxAddress))
	for k := range req.AuxAddress {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		args = append(args, "--aux-address", k+"="+req.AuxAddress[k])
	}
	return append(args, req.Name)
}

func (a *App) createResource(_ http.ResponseWriter, r *http.Request) (any, error) {
	kind := r.PathValue("kind")
	if kind != "network" && kind != "volume" {
		return nil, bad("不支持的资源类型")
	}
	var input struct {
		Name       string `json:"name"`
		Driver     string `json:"driver"`
		Mode       string `json:"mode"`
		Parent     string `json:"parent"`
		Subnet     string `json:"subnet"`
		Gateway    string `json:"gateway"`
		IPRange    string `json:"ipRange"`
		HostAccess bool   `json:"hostAccess"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	if err := assertName(input.Name); err != nil {
		return nil, err
	}
	req := NetworkCreateRequest{
		Name:       input.Name,
		Driver:     strings.ToLower(strings.TrimSpace(input.Driver)),
		Mode:       strings.ToLower(strings.TrimSpace(input.Mode)),
		Parent:     strings.TrimSpace(input.Parent),
		Subnet:     strings.TrimSpace(input.Subnet),
		Gateway:    strings.TrimSpace(input.Gateway),
		IPRange:    strings.TrimSpace(input.IPRange),
		HostAccess: input.HostAccess,
	}
	if kind == "network" {
		if req.Driver == "" {
			req.Driver = "bridge"
		}
		if req.Driver != "bridge" && req.Driver != "macvlan" {
			return nil, bad("仅支持创建 bridge 或 macvlan 网络")
		}
		if req.Driver == "macvlan" {
			if req.HostAccess && !a.opts.Demo && a.opts.MacvlanSync == nil {
				return nil, fail("当前环境未连接宿主机助手，无法启用 macvlan 宿主机互通", 503)
			}
			hostIP := ""
			if !a.opts.Demo && a.opts.MacvlanParents != nil {
				if parents, err := a.opts.MacvlanParents(r.Context()); err == nil {
					for _, p := range parents {
						if p.Name == req.Parent {
							hostIP = p.IPv4
							break
						}
					}
				}
			} else if a.opts.Demo {
				hostIP = "10.10.10.10"
			}
			if req.HostAccess && hostIP == "" {
				return nil, bad("所选父网卡当前没有有效的 IPv4 地址，无法启用宿主机互通")
			}
			if err := validateMacvlanCreateInput(&req, hostIP); err != nil {
				return nil, err
			}
		} else if req.Subnet != "" || req.Gateway != "" {
			if req.Subnet != "" {
				sub, err := netip.ParsePrefix(req.Subnet)
				if err != nil || !sub.Addr().Is4() {
					return nil, bad("子网须为有效的 IPv4 CIDR")
				}
				req.Subnet = sub.Masked().String()
			}
			if req.Gateway != "" {
				gw, err := netip.ParseAddr(req.Gateway)
				if err != nil || !gw.Is4() {
					return nil, bad("网关须为有效的 IPv4 地址")
				}
				req.Gateway = gw.String()
			}
		}
	}
	label := "网络"
	if kind == "volume" {
		label = "数据卷"
	}
	t, err := a.submitKeyedTask("resource:"+kind+":"+input.Name, "创建"+label+" · "+input.Name, func(ctx context.Context, out func(string)) error {
		if !a.opts.Demo {
			if kind == "network" && req.Driver == "macvlan" {
				if req.Mode == "dynamic" {
					out(fmt.Sprintf("创建 macvlan 网络 %s（动态 /32 手动 IP 模式，父网卡 %s，子网 %s，已锁定禁止自动分配）…\n", req.Name, req.Parent, req.Subnet))
				} else {
					out(fmt.Sprintf("创建 macvlan 网络 %s（父网卡 %s，子网 %s，IP 范围 %s）…\n", req.Name, req.Parent, req.Subnet, req.IPRange))
				}
			}
			if a.engine.api != nil {
				if err := a.engine.api.createNetwork(ctx, req, kind); err != nil {
					return err
				}
			} else {
				args := []string{kind, "create", input.Name}
				if kind == "network" && req.Driver == "macvlan" {
					args = macvlanCreateCLIArgs(req)
				} else if kind == "network" && (req.Subnet != "" || req.Gateway != "") {
					args = []string{"network", "create", "--driver", "bridge"}
					if req.Subnet != "" {
						args = append(args, "--subnet", req.Subnet)
					}
					if req.Gateway != "" {
						args = append(args, "--gateway", req.Gateway)
					}
					args = append(args, req.Name)
				}
				if _, err := a.engine.exec(ctx, args, RunOptions{OnOutput: out}); err != nil {
					return err
				}
			}
			if kind == "network" && req.Driver == "macvlan" && req.HostAccess {
				out("配置宿主机互通接口（Unraid 模式 shim + 精确路由 + ARP 防冲突）…\n")
				info, err := a.opts.MacvlanSync(ctx, req)
				if err != nil {
					out("宿主机互通配置失败，正在回滚删除 Docker 网络…\n")
					if a.engine.api != nil {
						_ = a.engine.api.removeResource(ctx, "network", req.Name)
					} else {
						_, _ = a.engine.exec(ctx, []string{"network", "rm", req.Name}, RunOptions{OnOutput: out})
					}
					return err
				}
				if info.Mode == "dynamic" {
					out(fmt.Sprintf("已启用动态 /32 宿主机互通：%s（宿主 IP %s，后续将按容器手动 IP 自动同步 /32 路由）。\n", info.ShimName, info.HostIP))
				} else {
					out(fmt.Sprintf("已启用宿主机互通：%s（路由 %s，宿主 IP %s）。\n", info.ShimName, info.RouteCIDR, info.HostIP))
				}
			}
			return nil
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if kind == "network" {
			if slices.ContainsFunc(a.db.Demo.Networks, func(n Network) bool { return n.Name == input.Name }) {
				return errors.New("资源名称已存在")
			}
			netItem := Network{ID: input.Name, Name: input.Name, Driver: req.Driver, Scope: "local", Subnet: "172.30.0.0/16", Containers: 0}
			if req.Driver == "macvlan" {
				netItem.Subnet = req.Subnet
				netItem.Gateway = req.Gateway
				netItem.Mode = req.Mode
				if req.Mode == "range" {
					netItem.IPRange = req.IPRange
				}
				netItem.Parent = req.Parent
				netItem.HostAccess = req.HostAccess
				if req.HostAccess {
					netItem.ShimName = "shim-" + req.Parent
				}
			} else if req.Subnet != "" {
				netItem.Subnet = req.Subnet
				netItem.Gateway = req.Gateway
			}
			a.db.Demo.Networks = append(a.db.Demo.Networks, netItem)
		} else {
			if slices.ContainsFunc(a.db.Demo.Volumes, func(v Volume) bool { return v.Name == input.Name }) {
				return errors.New("资源名称已存在")
			}
			a.db.Demo.Volumes = append(a.db.Demo.Volumes, Volume{input.Name, "local", "/var/lib/docker/volumes/" + input.Name + "/_data", false})
		}
		return nil
	}, true)
	return result(202, t), err
}
func (a *App) removeResource(_ http.ResponseWriter, r *http.Request) (any, error) {
	kind := r.PathValue("kind")
	if kind != "network" && kind != "volume" {
		return nil, bad("不支持的资源类型")
	}
	var input struct {
		Name    string `json:"name"`
		Confirm string `json:"confirm"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	if err := assertResource(input.Name); err != nil {
		return nil, err
	}
	if input.Confirm != input.Name {
		return nil, bad("请确认资源名称")
	}
	label := "网络"
	if kind == "volume" {
		label = "数据卷"
	}
	t, err := a.submitKeyedTask("resource:"+kind+":"+input.Name, "移除"+label+" · "+input.Name, func(ctx context.Context, out func(string)) error {
		if !a.opts.Demo {
			if a.engine.api != nil {
				if err := a.engine.api.removeResource(ctx, kind, input.Name); err != nil {
					return err
				}
			} else {
				if _, err := a.engine.exec(ctx, []string{kind, "rm", input.Name}, RunOptions{OnOutput: out}); err != nil {
					return err
				}
			}
			if kind == "network" && a.opts.MacvlanRemove != nil {
				if err := a.opts.MacvlanRemove(ctx, input.Name); err != nil {
					return fmt.Errorf("Docker 网络已删除，但宿主机路由清理失败：%w", err)
				}
			}
			return nil
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if kind == "network" {
			idx := slices.IndexFunc(a.db.Demo.Networks, func(n Network) bool { return n.Name == input.Name })
			if idx < 0 {
				return errors.New("资源不存在")
			}
			if a.db.Demo.Networks[idx].Containers > 0 || slices.Contains([]string{"bridge", "host", "none"}, input.Name) {
				return errors.New("此资源正在使用或是系统资源，无法移除")
			}
			a.db.Demo.Networks = slices.Delete(a.db.Demo.Networks, idx, idx+1)
		} else {
			idx := slices.IndexFunc(a.db.Demo.Volumes, func(v Volume) bool { return v.Name == input.Name })
			if idx < 0 {
				return errors.New("资源不存在")
			}
			if a.db.Demo.Volumes[idx].InUse {
				return errors.New("此资源正在使用或是系统资源，无法移除")
			}
			a.db.Demo.Volumes = slices.Delete(a.db.Demo.Volumes, idx, idx+1)
		}
		return nil
	}, true)
	return result(202, t), err
}
func (a *App) unusedVolumeNames(ctx context.Context) ([]string, error) {
	names := []string{}
	if a.opts.Demo {
		a.mu.Lock()
		defer a.mu.Unlock()
		for _, v := range a.db.Demo.Volumes {
			if !v.InUse {
				names = append(names, v.Name)
			}
		}
		return names, nil
	}
	if a.engine.api != nil {
		vols, err := a.engine.api.volumes(ctx, true)
		if err != nil {
			return nil, err
		}
		for _, v := range vols {
			if err := assertResource(v.Name); err != nil {
				return nil, err
			}
			names = append(names, v.Name)
		}
		return names, nil
	}
	text, err := a.engine.exec(ctx, []string{"volume", "ls", "--filter", "dangling=true", "--format", "{{.Name}}"}, RunOptions{FullOutput: true})
	if err != nil {
		return nil, err
	}
	for _, name := range strings.Fields(text) {
		if err := assertResource(name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, nil
}
func (a *App) pruneVolumes(_ http.ResponseWriter, r *http.Request) (any, error) {
	var input struct {
		Confirm string   `json:"confirm"`
		Names   []string `json:"names"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	if input.Confirm != "PRUNE_VOLUMES" {
		return nil, bad("请确认永久清理未使用数据卷")
	}
	if len(input.Names) == 0 || len(input.Names) > 1000 {
		return nil, bad("请选择 1–1000 个已预览的数据卷")
	}
	selected := []string{}
	for _, name := range input.Names {
		if err := assertResource(name); err != nil {
			return nil, err
		}
		if !slices.Contains(selected, name) {
			selected = append(selected, name)
		}
	}
	t, err := a.submitKeyedTask("volume-prune", "清理未使用数据卷", func(ctx context.Context, out func(string)) error {
		unused, err := a.unusedVolumeNames(ctx)
		if err != nil {
			return err
		}
		removed, failed := 0, 0
		for _, name := range selected {
			if !slices.Contains(unused, name) {
				out("跳过 " + name + "：已被容器引用或已不存在。\n")
				continue
			}
			var err error
			if a.opts.Demo {
				a.mu.Lock()
				a.db.Demo.Volumes = slices.DeleteFunc(a.db.Demo.Volumes, func(v Volume) bool { return v.Name == name })
				a.mu.Unlock()
			} else if a.engine.api != nil {
				err = a.engine.api.removeResource(ctx, "volume", name)
			} else {
				_, err = a.engine.exec(ctx, []string{"volume", "rm", name}, RunOptions{OnOutput: out})
			}
			if err != nil {
				failed++
				out("保留 " + name + "：" + err.Error() + "\n")
			} else {
				removed++
				out("已删除 " + name + "\n")
			}
		}
		out(fmt.Sprintf("已删除 %d 个数据卷，跳过 %d 个。\n", removed, len(selected)-removed-failed))
		if failed > 0 {
			return fmt.Errorf("%d 个数据卷未能删除，请查看上方输出", failed)
		}
		return nil
	}, true)
	return result(202, t), err
}
