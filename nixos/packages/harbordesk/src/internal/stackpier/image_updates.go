package stackpier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

const imagePinsFile = ".stackpier-images.json"
const originalImageLabel = "io.stackpier.original-image"
const containerBlacklistPrefix = "container:"

type imagePin struct {
	Image      string            `json:"image"`
	PullPolicy string            `json:"pull_policy"`
	Labels     map[string]string `json:"labels"`
}
type imagePins struct {
	Services map[string]imagePin `json:"services"`
}

// This is the only additional Compose file managed by StackPier. It persists so
// subsequent starts and Docker's Compose labels retain a valid project source.
func projectWithImagePins(project Project) (Project, error) {
	dir := project.Directory
	if dir == "" {
		dir = filepath.Dir(project.ComposeFile)
	}
	file := filepath.Join(dir, imagePinsFile)
	data, err := readLimited(file, maxComposeBytes)
	if errors.Is(err, os.ErrNotExist) {
		return project, nil
	}
	if err != nil {
		return project, err
	}
	var pins imagePins
	if err := json.Unmarshal(data, &pins); err != nil {
		return project, fmt.Errorf("无法读取镜像版本锁定文件：%w", err)
	}
	if pins.Services == nil {
		return project, errors.New("镜像版本锁定文件缺少 services，请检查 .stackpier-images.json")
	}
	for service, pin := range pins.Services {
		if service == "" || !strings.HasPrefix(pin.Image, "sha256:") || pin.PullPolicy != "never" || pin.Labels[originalImageLabel] == "" {
			return project, errors.New("镜像版本锁定文件无效，请检查 .stackpier-images.json")
		}
	}
	if len(project.ComposeFiles) == 0 {
		project.ComposeFiles = []string{project.ComposeFile}
	}
	if !slices.Contains(project.ComposeFiles, file) {
		project.ComposeFiles = append(slices.Clone(project.ComposeFiles), file)
	}
	return project, nil
}

func containerIsExcluded(rules []string, container Container) bool {
	return slices.Contains(rules, containerBlacklistPrefix+container.Name)
}

// Resolve enabled services plus existing regular services whose profiles were enabled at creation.
func (a *App) imageUpdateConfig(ctx context.Context, stack string, project Project, containers []Container) (composeConfig, error) {
	opts := RunOptions{Timeout: time.Minute, FullOutput: true}
	source, configErr := a.engine.Compose(ctx, stack, []string{"config"}, opts, &project)
	config := composeConfig{}
	if configErr == nil {
		config, configErr = validateCompose(source)
	}
	missing := false
	for _, c := range containers {
		if c.Stack == stack && !c.OneOff && c.Service != "" && config.Services[c.Service] == nil {
			missing = true
		}
	}
	if !missing {
		return config, configErr
	}
	// The raw model includes inactive profiles without resolving their env_file contents.
	source, err := a.engine.Compose(ctx, stack, []string{"config", "--no-interpolate"}, opts, &project)
	if err != nil {
		return config, err
	}
	all, err := validateCompose(source)
	if err != nil {
		return config, err
	}
	selected := map[string]bool{}
	for name, service := range all.Services {
		profiles, _ := service["profiles"].([]any)
		if len(profiles) == 0 || config.Services[name] != nil {
			selected[name] = true
		}
	}
	extra := false
	for _, c := range containers {
		if c.Stack == stack && !c.OneOff && all.Services[c.Service] != nil && config.Services[c.Service] == nil {
			selected[c.Service] = true
			extra = true
		}
	}
	if !extra {
		return config, configErr
	}
	var services []string
	for name := range selected {
		services = append(services, name)
	}
	sort.Strings(services)
	source, err = a.engine.Compose(ctx, stack, append([]string{"config"}, services...), opts, &project)
	if err != nil {
		return config, err
	}
	return validateCompose(source)
}

// Pull only selected services with available updates, then reconcile enabled services.
// Protected services use immutable local IDs even when a selected service shares a tag.
func (a *App) composeImageUpdate(ctx context.Context, out func(string), stack Stack, project Project, onlyContainer string, excluded []string, updatedImages map[string]bool, alreadyPulled map[string]bool) error {
	base := project
	base.ComposeFiles = slices.DeleteFunc(slices.Clone(base.ComposeFiles), func(file string) bool { return filepath.Base(file) == imagePinsFile })
	if len(base.ComposeFiles) == 0 {
		base.ComposeFiles = []string{base.ComposeFile}
	}
	filtered := onlyContainer != "" || len(excluded) > 0 || slices.ContainsFunc(project.ComposeFiles, func(file string) bool { return filepath.Base(file) == imagePinsFile })
	opts := RunOptions{Timeout: 15 * time.Minute, OnOutput: out}
	current, err := a.engine.Snapshot(ctx, true)
	if err != nil {
		return err
	}
	config, err := a.imageUpdateConfig(ctx, stack.Name, base, current.Containers)
	if err != nil {
		return err
	}
	var enabled []string
	for name := range config.Services {
		enabled = append(enabled, name)
	}
	sort.Strings(enabled)
	var checks []serviceProbe
	prepare := func() error {
		checks = liveEndpoints(ctx, stack.Name, current.Containers)
		if !stack.Managed {
			return nil
		}
		pins, _ := stackPins(stack.Name, current.Containers)
		_, e := a.backupConfigForUpgrade("升级前 · "+stack.Name, out, []string{stack.Name}, &pins)
		return e
	}
	if !filtered && updatedImages == nil {
		if err := prepare(); err != nil {
			return err
		}
		if _, err := a.engine.Compose(ctx, stack.Name, append([]string{"pull"}, enabled...), opts, &base); err != nil {
			return err
		}
		_, err := a.engine.Compose(ctx, stack.Name, append([]string{"up", "-d"}, enabled...), opts, &base)
		return a.checkUpgrade(ctx, stack, base, current.Containers, out, checks, err)
	}
	protected := map[string]bool{}
	targetService := ""
	serviceImages := map[string]string{}
	for _, container := range current.Containers {
		if container.Stack != stack.Name || container.OneOff {
			continue
		}
		if container.Service != "" && container.Image != "" && !strings.HasPrefix(container.Image, "sha256:") && serviceImages[container.Service] == "" {
			serviceImages[container.Service] = container.Image
		}
		if container.ID == onlyContainer {
			targetService = container.Service
		}
		if slices.Contains(excluded, container.Name) {
			if container.Service == "" {
				return fmt.Errorf("无法确认黑名单容器 %s 的 Compose 服务，已取消更新", container.Name)
			}
			protected[container.Service] = true
		}
	}
	if onlyContainer != "" && targetService == "" {
		return errors.New("目标容器已不存在或缺少 Compose 服务标签，请刷新后重试")
	}
	if onlyContainer != "" {
		if _, ok := config.Services[targetService]; !ok {
			return errors.New("目标容器的服务不在当前 Compose 配置中")
		}
		for service := range config.Services {
			if service != targetService {
				protected[service] = true
			}
		}
	}
	pins := imagePins{Services: map[string]imagePin{}}
	if filtered {
		for _, container := range current.Containers {
			if container.Stack != stack.Name || container.OneOff || !protected[container.Service] {
				continue
			}
			if !strings.HasPrefix(container.ImageID, "sha256:") {
				return fmt.Errorf("无法读取容器 %s 的当前镜像 ID，已取消更新", container.Name)
			}
			if _, ok := config.Services[container.Service]; !ok {
				return fmt.Errorf("黑名单容器 %s 的服务不在当前 Compose 配置中", container.Name)
			}
			if previous, ok := pins.Services[container.Service]; ok && previous.Image != container.ImageID {
				return fmt.Errorf("服务 %s 的副本使用不同镜像版本，无法安全重新部署", container.Service)
			}
			pins.Services[container.Service] = imagePin{container.ImageID, "never", map[string]string{originalImageLabel: container.Image}}
		}
	}
	var services []string
	var pulledImages []string
	redeployNeeded := false
	for name, service := range config.Services {
		if protected[name] {
			continue
		}
		configuredImage, _ := service["image"].(string)
		if configuredImage == "" {
			continue
		}
		svcImage := serviceImages[name]
		if svcImage == "" {
			svcImage = configuredImage
		}
		if updatedImages != nil {
			if !updatedImages[svcImage] || service["build"] != nil {
				continue
			}
			if alreadyPulled != nil && alreadyPulled[svcImage] {
				redeployNeeded = true
				continue
			}
		}
		services = append(services, name)
		if svcImage != "" && !slices.Contains(pulledImages, svcImage) {
			pulledImages = append(pulledImages, svcImage)
		}
	}
	if len(services) == 0 && !redeployNeeded {
		out("没有可更新的服务，所有目标容器均已保留当前版本。\n")
		return nil
	}
	if filtered {
		for _, container := range current.Containers {
			if container.Stack == stack.Name && !container.OneOff && protected[container.Service] {
				out(fmt.Sprintf("保留容器 %s 当前镜像 %s。\n", container.Name, container.ImageID))
			}
		}
	}
	if err := prepare(); err != nil {
		return err
	}
	if len(services) > 0 {
		sort.Strings(services)
		out("拉取服务镜像：" + strings.Join(services, "、") + "\n")
		if _, err := a.engine.Compose(ctx, stack.Name, append([]string{"pull"}, services...), opts, &base); err != nil {
			return err
		}
		if alreadyPulled != nil {
			for _, img := range pulledImages {
				alreadyPulled[img] = true
			}
		}
	} else {
		out("目标镜像已在本次任务中拉取，跳过重复拉取。\n")
	}
	if filtered {
		dir := base.Directory
		if dir == "" {
			dir = filepath.Dir(base.ComposeFile)
		}
		file := filepath.Join(dir, imagePinsFile)
		previous, readErr := readLimited(file, maxComposeBytes)
		if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
			return readErr
		}
		if err := persist(file, pins); err != nil {
			return fmt.Errorf("无法保存容器镜像版本，未重新部署：%w", err)
		}
		deployment, err := projectWithImagePins(base)
		if err == nil {
			out("重新部署整个应用栈，保留未更新服务的当前镜像版本。\n")
			_, err = a.engine.Compose(ctx, stack.Name, append([]string{"up", "-d", "--pull", "never", "--no-build"}, enabled...), opts, &deployment)
		}
		if err == nil {
			return a.checkUpgrade(ctx, stack, base, current.Containers, out, checks, nil)
		}
		var rollback error
		if readErr == nil {
			rollback = persistText(file, previous)
		} else {
			rollback = os.Remove(file)
			if errors.Is(rollback, os.ErrNotExist) {
				rollback = nil
			}
		}
		if rollback != nil {
			return fmt.Errorf("%w；恢复镜像锁定文件失败：%v，请核实运行状态", err, rollback)
		}
		return a.checkUpgrade(ctx, stack, base, current.Containers, out, checks, err)
	}
	out("重新部署应用栈，应用已更新的镜像。\n")
	_, err = a.engine.Compose(ctx, stack.Name, append([]string{"up", "-d", "--pull", "never", "--no-build"}, enabled...), opts, &base)
	return a.checkUpgrade(ctx, stack, base, current.Containers, out, checks, err)
}
