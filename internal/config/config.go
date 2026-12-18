// Package config 负责进程级配置（只能通过环境变量/启动参数提供，运行期不热改）。
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	DefaultPort    = 8666
	DefaultDataDir = "/app/data"
)

// Config 进程级配置。
type Config struct {
	// Root 是挂载进容器的影视目录（已整理好的 .strm 作品库）。
	Root string
	// DataDir 存放 state.json / settings.json。
	DataDir string
	// Port 是 Web 面板与 API 监听端口。
	Port int
	// LogLevel: debug|info|warn|error
	LogLevel string
}

// Load 从环境变量加载进程级配置。
// 必填：STRM_ROOT（或启动参数 -root）。
func Load() (Config, error) {
	cfg := Config{
		Root:     strings.TrimSpace(os.Getenv("STRM_ROOT")),
		DataDir:  strings.TrimSpace(os.Getenv("DATA_DIR")),
		Port:     DefaultPort,
		LogLevel: strings.ToLower(strings.TrimSpace(os.Getenv("LOG_LEVEL"))),
	}
	if cfg.DataDir == "" {
		cfg.DataDir = DefaultDataDir
	}
	if p := strings.TrimSpace(os.Getenv("PORT")); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n <= 0 || n > 65535 {
			return cfg, fmt.Errorf("PORT 无效：%q", p)
		}
		cfg.Port = n
	}
	if cfg.LogLevel == "" {
		cfg.LogLevel = "info"
	}
	return cfg, nil
}

// Validate 校验并规范化进程级配置。
func (c *Config) Validate() error {
	if strings.TrimSpace(c.Root) == "" {
		return fmt.Errorf("缺少 STRM_ROOT：请指定挂载的影视根目录")
	}
	abs, err := filepath.Abs(c.Root)
	if err != nil {
		return fmt.Errorf("STRM_ROOT 无效：%w", err)
	}
	c.Root = abs
	st, err := os.Stat(c.Root)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("STRM_ROOT 目录不存在：%s", c.Root)
		}
		return fmt.Errorf("无法访问 STRM_ROOT：%w", err)
	}
	if !st.IsDir() {
		return fmt.Errorf("STRM_ROOT 不是目录：%s", c.Root)
	}
	if strings.TrimSpace(c.DataDir) == "" {
		c.DataDir = DefaultDataDir
	}
	dataAbs, err := filepath.Abs(c.DataDir)
	if err != nil {
		return fmt.Errorf("DATA_DIR 无效：%w", err)
	}
	c.DataDir = dataAbs
	if err := os.MkdirAll(c.DataDir, 0o755); err != nil {
		return fmt.Errorf("无法创建 DATA_DIR：%w", err)
	}
	return nil
}
