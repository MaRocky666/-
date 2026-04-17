// Package analyzer 实现趋势评分算法。
// 分析器是纯函数：给定信号数据点切片，返回计算指标而无副作用。
// 这使得单元测试极其简单，也便于后续替换算法（如基于 ML 的方案）。
package analyzer

import (
	"math"
	"sort"

	"github.com/ruoyu-ma/trendpulse/internal/config"
	"github.com/ruoyu-ma/trendpulse/pkg/models"
)

type Analyzer struct {
	cfg config.AnalyzerConfig
}

func New(cfg config.AnalyzerConfig) *Analyzer {
	return &Analyzer{cfg: cfg}
}

// AnalysisResult 持有单个趋势的计算指标。
// 这些是内部类型（不复用 models），因为分析器不应决定存储或 API 格式——
// 它只产出数字。
type AnalysisResult struct {
	LifecycleStage        models.LifecycleStage
	BurstScore            float64
	GrowthRate            float64
	CreatorDiversityScore float64
	VelocityScore         float64
}

// Analyze 计算趋势的生命周期阶段和爆发分数。
// 输入切片在排序前被复制，以避免修改调用方的数据——这很关键，
// 因为 service 层可能复用同一切片用于多个目的（如记录原始顺序）。
func (a *Analyzer) Analyze(signals []models.SignalDataPoint) (*AnalysisResult, error) {
	if len(signals) < a.cfg.Burst.MinDataPoints {
		return &AnalysisResult{
			LifecycleStage: models.StageEmerging,
			BurstScore:     0,
		}, nil
	}

	sorted := make([]models.SignalDataPoint, len(signals))
	copy(sorted, signals)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Timestamp.Before(sorted[j].Timestamp)
	})

	growthRate := a.calculateGrowthRate(sorted)
	creatorDiversity := a.calculateCreatorDiversity(sorted)
	velocity := a.calculateVelocity(sorted)

	stage := a.classifyLifecycle(growthRate, velocity)

	burstScore := a.calculateBurstScore(growthRate, creatorDiversity, velocity)
	burstScore = clamp(burstScore, 0, 100)

	return &AnalysisResult{
		LifecycleStage:        stage,
		BurstScore:            math.Round(burstScore*100) / 100,
		GrowthRate:            math.Round(growthRate*10000) / 10000,
		CreatorDiversityScore: math.Round(creatorDiversity*100) / 100,
		VelocityScore:         math.Round(velocity*100) / 100,
	}, nil
}

// calculateGrowthRate 比较最近回溯窗口内的平均使用量与早期时段的平均值。
// 正值表示趋势在获得动量；负值表示在失去动量。
//
// 使用均值（而非点对点）来平滑每小时噪声。回溯窗口（默认 6 小时）
// 是权衡结果：太短会对噪声过度反应，太长会错过爆发的早期信号。
func (a *Analyzer) calculateGrowthRate(signals []models.SignalDataPoint) float64 {
	if len(signals) < 2 {
		return 0
	}

	lookback := a.cfg.Burst.LookbackHours
	if lookback > len(signals) {
		lookback = len(signals)
	}

	recent := signals[len(signals)-lookback:]
	older := signals[:len(signals)-lookback]

	recentAvg := avgUsage(recent)
	olderAvg := avgUsage(older)

	if olderAvg == 0 {
		if recentAvg > 0 {
			return 1.0
		}
		return 0
	}

	return (recentAvg - olderAvg) / olderAvg
}

// calculateCreatorDiversity 衡量趋势是否随时间扩散到更多创作者。
// 由众多创作者驱动的趋势比由少数大 V 驱动的趋势更具韧性。
//
// 限制在 [0, 1] 是因为创作者负增长（创作者放弃趋势）已被增长率指标
// 捕获——我们不想双重惩罚。
func (a *Analyzer) calculateCreatorDiversity(signals []models.SignalDataPoint) float64 {
	if len(signals) < 2 {
		return 0
	}

	lookback := a.cfg.Burst.LookbackHours
	if lookback > len(signals) {
		lookback = len(signals)
	}

	recent := signals[len(signals)-lookback:]
	older := signals[:len(signals)-lookback]

	recentCreators := avgCreators(recent)
	olderCreators := avgCreators(older)

	if olderCreators == 0 {
		if recentCreators > 0 {
			return 1.0
		}
		return 0
	}

	growth := (recentCreators - olderCreators) / float64(olderCreators)
	return clamp(growth, 0, 1)
}

// calculateVelocity 衡量趋势增长的加速度。
// 将信号时间线分为两半并比较增长率，我们检测趋势是在加速（正速度）
// 还是在减速（负速度）。
//
// 这是区分"上升期"和"高峰期"的关键：两者都有高增长率，但只有
// 上升期有正速度。
func (a *Analyzer) calculateVelocity(signals []models.SignalDataPoint) float64 {
	if len(signals) < 3 {
		return 0
	}

	n := len(signals)
	mid := n / 2

	firstHalf := signals[:mid]
	secondHalf := signals[mid:]

	firstGrowth := growthBetween(firstHalf, len(firstHalf)/2)
	secondGrowth := growthBetween(secondHalf, len(secondHalf)/2)

	acceleration := secondGrowth - firstGrowth
	return clamp(acceleration, -1, 1)
}

// classifyLifecycle 将增长率和速度映射到生命周期阶段。
// 决策树从最具体到最一般排序：先检查衰退期（负增长），然后萌芽期
// （低增长），然后高峰期（高增长但减速），上升期是所有其他正增长的默认值。
//
// 高峰期阈值使用速度来区分仍在加速的趋势（上升期）和已达峰并开始
// 放缓的趋势（高峰期）。
func (a *Analyzer) classifyLifecycle(growthRate, velocity float64) models.LifecycleStage {
	t := a.cfg.Thresholds

	if growthRate < t.DecliningThreshold {
		return models.StageDeclining
	}

	if growthRate < t.EmergingMaxGrowth {
		return models.StageEmerging
	}

	if growthRate >= t.PeakingMinGrowth && velocity < t.PeakingVelocityThresh {
		return models.StagePeaking
	}

	return models.StageRising
}

// calculateBurstScore 计算 0-100 的分数，表示趋势在未来 48 小时内
// 爆发的可能性。
//
// 公式是三个归一化维度的加权和：
//   - 增长率：sigmoid 归一化，使中等增长（约 50%）映射到中点，
//     极端增长饱和接近 1.0
//   - 创作者多样性：已从 calculateCreatorDiversity 得到 [0, 1]
//   - 速度：线性映射从 [-1, 1] 到 [0, 1]
//
// 使用 sigmoid 归一化（而非线性）是刻意的：它在中点附近产生急剧过渡，
// 使分数对 20-80% 范围内有意义的增长差异更敏感。
func (a *Analyzer) calculateBurstScore(growthRate, creatorDiversity, velocity float64) float64 {
	w := a.cfg.Weights

	growthNorm := a.normalizeSigmoid(growthRate, 0.5)
	velocityNorm := (velocity + 1) / 2

	score := w.GrowthRate*growthNorm +
		w.CreatorDiversity*creatorDiversity +
		w.Velocity*velocityNorm

	return score * 100
}

func avgUsage(signals []models.SignalDataPoint) float64 {
	if len(signals) == 0 {
		return 0
	}
	sum := 0
	for _, s := range signals {
		sum += s.UsageCount
	}
	return float64(sum) / float64(len(signals))
}

func avgCreators(signals []models.SignalDataPoint) float64 {
	if len(signals) == 0 {
		return 0
	}
	sum := 0
	for _, s := range signals {
		sum += s.UniqueCreators
	}
	return float64(sum) / float64(len(signals))
}

func growthBetween(signals []models.SignalDataPoint, offset int) float64 {
	if len(signals) < offset+1 {
		return 0
	}
	old := signals[0].UsageCount
	new := signals[offset].UsageCount
	if old == 0 {
		return 0
	}
	return float64(new-old) / float64(old)
}

func clamp(val, min, max float64) float64 {
	if val < min {
		return min
	}
	if val > max {
		return max
	}
	return val
}

// normalizeSigmoid 使用逻辑函数将值映射到 [0, 1]。
// 陡峭度参数（k）控制曲线在中点附近的过渡有多急剧。
// k 越高 = 过渡越尖锐 = 评分越接近二元化。k=10 给出平滑但果断的 S 曲线。
func (a *Analyzer) normalizeSigmoid(x, midpoint float64) float64 {
	k := a.cfg.SigmoidSteepness
	return 1.0 / (1.0 + math.Exp(-k*(x-midpoint)))
}
