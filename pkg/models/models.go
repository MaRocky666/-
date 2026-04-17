// Package models 定义跨层共享的领域类型。
// 这里的类型刻意保持扁平（无嵌套结构体），目的是将领域模型与数据库 schema
// 和 API 响应格式解耦。如果存储格式或 JSON 契约发生变化，只需修改 repository
// 和 handler 层——核心分析器不受影响。
package models

import "time"

// LifecycleStage 表示趋势生命周期的四个阶段。
// 使用类型化字符串而非 iota 枚举，是为了让日志、数据库行和 API 响应中的值
// 自带语义，无需额外的映射转换。
type LifecycleStage string

const (
	StageEmerging  LifecycleStage = "emerging"
	StageRising    LifecycleStage = "rising"
	StagePeaking   LifecycleStage = "peaking"
	StageDeclining LifecycleStage = "declining"
)

// Trend 是趋势实体的聚合根。
// Category 用字符串切片（在 SQLite 中存为 JSON）而非规范化关联表，
// 这是刻意的反规范化：MVP 阶段分类查询只读且基数低，JOIN 的开销
// 远大于 JSON 解析的开销。
type Trend struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Category  []string  `json:"category"`
	Region    string    `json:"region"`
	FirstSeen time.Time `json:"first_seen"`
}

// SignalDataPoint 表示趋势的单个小时级观测数据。
// 指标以原始整数存储，聚合计算（均值、总和、增长率）在 analyzer 层完成
// 而非 SQL 中——这样调整评分公式时不需要改动存储层。
type SignalDataPoint struct {
	ID             int64     `json:"id"`
	TrendID        string    `json:"trend_id"`
	Timestamp      time.Time `json:"timestamp"`
	UsageCount     int       `json:"usage_count"`
	UniqueCreators int       `json:"unique_creators"`
	AvgViews       int       `json:"avg_views"`
}

// TrendAnalysisResult 存储趋势的计算结果。
// 与 Trend 分表存放，使得重新分析（如调参后）可以只更新结果表，
// 不触碰原始信号数据。BurstScore 在导入时预计算而非每次 API 调用时实时计算，
// 这是用存储空间换取读取延迟的权衡。
type TrendAnalysisResult struct {
	ID                    int64          `json:"id"`
	TrendID               string         `json:"trend_id"`
	LifecycleStage        LifecycleStage `json:"lifecycle_stage"`
	BurstScore            float64        `json:"burst_score"`
	GrowthRate            float64        `json:"growth_rate"`
	CreatorDiversityScore float64        `json:"creator_diversity_score"`
	VelocityScore         float64        `json:"velocity_score"`
	AnalyzedAt            time.Time      `json:"analyzed_at"`
}

// TrendDetail 是 /trends/{id} 接口的只读 DTO。
// 内嵌 Trend 并附加分析结果和历史数据，但不作为数据库实体使用，
// 以避免响应格式与存储 schema 耦合。
// AnalysisResult 用指针（omitempty）是为了让尚未分析的趋势仍返回
// 有效响应而非零值结构体——前端可以区分"无数据"和"待分析"。
type TrendDetail struct {
	Trend
	AnalysisResult *TrendAnalysisResult `json:"analysis_result,omitempty"`
	SignalHistory  []SignalDataPoint    `json:"signal_history"`
}

// APIResponse 是所有 JSON 响应的统一信封。
// 使用单一信封（而非裸数组或异构格式）让前端消费者可以用一个解码器
// 处理成功和错误路径。Data 字段用 interface{} 使每个 handler 可以
// 返回自己的载荷结构，无需为每个端点定义包装结构体。
type APIResponse struct {
	Code    int         `json:"code"`
	Message string      `json:"message"`
	Data    interface{} `json:"data,omitempty"`
}
