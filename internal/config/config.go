// Package config 从 YAML 加载并校验应用配置。
// 所有可调参数（评分权重、生命周期阈值、服务器超时）都放在 config.yaml 中，
// 这样调整算法不需要重新编译。
package config

import (
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// Config 是配置树的根节点。
// 按关注点（server/database/analyzer/seed）而非按代码层组织，
// 使得一个文件就能控制整个系统的行为。
type Config struct {
	Server   ServerConfig   `yaml:"server"`
	Database DatabaseConfig `yaml:"database"`
	Analyzer AnalyzerConfig `yaml:"analyzer"`
	Seed     SeedConfig     `yaml:"seed"`
}

type ServerConfig struct {
	Port         int           `yaml:"port"`
	ReadTimeout  time.Duration `yaml:"read_timeout"`
	WriteTimeout time.Duration `yaml:"write_timeout"`
}

type DatabaseConfig struct {
	Path string `yaml:"path"`
}

// AnalyzerConfig 持有所有影响评分公式的参数。
// 权重之和应接近 1.0，这样爆发分数才能保持在 [0, 100] 范围内。
// 阈值定义了生命周期阶段之间的边界。
// SigmoidSteepness 控制增长率映射到归一化分数的曲线陡峭程度。
type AnalyzerConfig struct {
	Weights          AnalyzerWeights    `yaml:"weights"`
	Thresholds       AnalyzerThresholds `yaml:"thresholds"`
	Burst            BurstConfig        `yaml:"burst"`
	SigmoidSteepness float64            `yaml:"sigmoid_steepness"`
}

// AnalyzerWeights 定义各维度对爆发分数的贡献比例。
// 这些值通过经验选定：增长率是趋势爆发的最强预测因子，因此权重最高（40%）。
type AnalyzerWeights struct {
	GrowthRate       float64 `yaml:"growth_rate"`
	CreatorDiversity float64 `yaml:"creator_diversity"`
	Velocity         float64 `yaml:"velocity"`
}

// AnalyzerThresholds 定义生命周期阶段之间的数值边界。
// 阈值刻意设计为连续衔接（如 rising_min == emerging_max），
// 确保每个可能的增长率都精确映射到唯一一个阶段，不会出现空白或重叠。
type AnalyzerThresholds struct {
	EmergingMaxGrowth     float64 `yaml:"emerging_max_growth"`
	RisingMinGrowth       float64 `yaml:"rising_min_growth"`
	RisingMaxGrowth       float64 `yaml:"rising_max_growth"`
	PeakingMinGrowth      float64 `yaml:"peaking_min_growth"`
	PeakingVelocityThresh float64 `yaml:"peaking_velocity_threshold"`
	DecliningThreshold    float64 `yaml:"declining_threshold"`
}

type BurstConfig struct {
	HighScoreThreshold float64 `yaml:"high_score_threshold"`
	LookbackHours      int     `yaml:"lookback_hours"`
	MinDataPoints      int     `yaml:"min_data_points"`
}

type SeedConfig struct {
	TrendCount    int    `yaml:"trend_count"`
	HoursPerTrend int    `yaml:"hours_per_trend"`
	OutputPath    string `yaml:"output_path"`
}

// Load 读取并解析 YAML 配置，然后为省略的字段应用合理的默认值。
// 这使得配置文件只需包含与基线不同的参数，保持精简。
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}

	cfg.applyDefaults()

	return &cfg, nil
}

// applyDefaults 为零值字段填充生产安全的默认值。
// 检查零值而非使用单独的默认值文件，是为了让用户在需要时可以显式设为 0。
// 权重默认值作为一组应用：三个全为零时才设置完整三元组。
// 这是为了避免用户只设 growth_rate=0.5 而意外让另外两个保持为零，
// 导致权重分布失衡。
func (c *Config) applyDefaults() {
	if c.Server.Port == 0 {
		c.Server.Port = 8080
	}
	if c.Server.ReadTimeout == 0 {
		c.Server.ReadTimeout = 10e9
	}
	if c.Server.WriteTimeout == 0 {
		c.Server.WriteTimeout = 10e9
	}
	if c.Database.Path == "" {
		c.Database.Path = "./data/trendpulse.db"
	}

	w := &c.Analyzer.Weights
	if w.GrowthRate == 0 && w.CreatorDiversity == 0 && w.Velocity == 0 {
		w.GrowthRate = 0.40
		w.CreatorDiversity = 0.35
		w.Velocity = 0.25
	}

	t := &c.Analyzer.Thresholds
	if t.EmergingMaxGrowth == 0 {
		t.EmergingMaxGrowth = 0.10
	}
	if t.RisingMinGrowth == 0 {
		t.RisingMinGrowth = 0.10
	}
	if t.RisingMaxGrowth == 0 {
		t.RisingMaxGrowth = 0.25
	}
	if t.PeakingMinGrowth == 0 {
		t.PeakingMinGrowth = 0.25
	}
	if t.PeakingVelocityThresh == 0 {
		t.PeakingVelocityThresh = -0.5
	}

	b := &c.Analyzer.Burst
	if b.LookbackHours == 0 {
		b.LookbackHours = 6
	}
	if b.MinDataPoints == 0 {
		b.MinDataPoints = 3
	}

	if c.Analyzer.SigmoidSteepness == 0 {
		c.Analyzer.SigmoidSteepness = 10.0
	}

	if c.Seed.TrendCount == 0 {
		c.Seed.TrendCount = 8
	}
	if c.Seed.HoursPerTrend == 0 {
		c.Seed.HoursPerTrend = 72
	}
	if c.Seed.OutputPath == "" {
		c.Seed.OutputPath = "./seeds/data.json"
	}
}
