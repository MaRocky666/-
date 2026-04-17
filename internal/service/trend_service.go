// Package service 编排导入、分析和存储之间的业务逻辑。
// 它是唯一知道所有三个依赖的层——这是刻意的。service 层是用例的
// 组合根，而每个依赖保持独立可测试。
package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/ruoyu-ma/trendpulse/internal/analyzer"
	"github.com/ruoyu-ma/trendpulse/internal/ingestor"
	"github.com/ruoyu-ma/trendpulse/internal/repository"
	"github.com/ruoyu-ma/trendpulse/pkg/models"
)

// ErrTrendNotFound 在请求的趋势 ID 不存在时返回。
// 使用哨兵错误（而非检查 sql.ErrNoRows）将 service 层与存储实现解耦。
var ErrTrendNotFound = errors.New("trend not found")

type TrendService struct {
	repo     *repository.Repository
	ingestor *ingestor.Ingestor
	analyzer *analyzer.Analyzer
}

func New(repo *repository.Repository, ingestor *ingestor.Ingestor, analyzer *analyzer.Analyzer) *TrendService {
	return &TrendService{
		repo:     repo,
		ingestor: ingestor,
		analyzer: analyzer,
	}
}

// Ingest 从所有源获取数据、持久化并运行分析。
// 三个步骤（获取 → 保存 → 分析）是顺序的，因为分析依赖持久化数据。
// 任何步骤失败都会中止整个操作——部分导入会产生误导性的仪表盘结果。
func (s *TrendService) Ingest(ctx context.Context) error {
	trends, signals, err := s.ingestor.IngestAll(ctx)
	if err != nil {
		return fmt.Errorf("ingest data: %w", err)
	}

	for _, t := range trends {
		if err := s.repo.SaveTrend(t); err != nil {
			return fmt.Errorf("save trend %s: %w", t.ID, err)
		}
	}

	for _, sig := range signals {
		if err := s.repo.SaveSignalDataPoint(sig); err != nil {
			return fmt.Errorf("save signal: %w", err)
		}
	}

	if err := s.AnalyzeAll(ctx); err != nil {
		return fmt.Errorf("analyze trends: %w", err)
	}

	return nil
}

// AnalyzeAll 重新计算数据库中每个趋势的分析结果。
// 循环内的 context 检查允许操作被取消（如 main.go 中的 30 秒超时），
// 而不会留下部分结果。每个趋势独立分析——一个趋势的失败不会阻止
// 其他趋势的分析（尽管当前实现在错误时提前返回；可以改为收集错误并继续）。
func (s *TrendService) AnalyzeAll(ctx context.Context) error {
	trends, err := s.repo.GetAllTrends()
	if err != nil {
		return err
	}

	for _, t := range trends {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		signals, err := s.repo.GetSignalHistory(t.ID)
		if err != nil {
			return fmt.Errorf("get signals for %s: %w", t.ID, err)
		}

		result, err := s.analyzer.Analyze(signals)
		if err != nil {
			return fmt.Errorf("analyze %s: %w", t.ID, err)
		}

		if err := s.repo.SaveAnalysisResult(models.TrendAnalysisResult{
			TrendID:               t.ID,
			LifecycleStage:        result.LifecycleStage,
			BurstScore:            result.BurstScore,
			GrowthRate:            result.GrowthRate,
			CreatorDiversityScore: result.CreatorDiversityScore,
			VelocityScore:         result.VelocityScore,
		}); err != nil {
			return fmt.Errorf("save result for %s: %w", t.ID, err)
		}
	}

	return nil
}

func (s *TrendService) ListTrends(ctx context.Context, stage *models.LifecycleStage) ([]models.Trend, error) {
	if stage != nil {
		return s.repo.GetTrendsByStage(*stage)
	}
	return s.repo.GetAllTrends()
}

// GetTrendDetail 组装趋势的完整视图：元数据、分析和信号历史。
// 分析结果是可选的（未计算时为 nil），因为趋势可能在首次分析运行前
// 就已存在于数据库中。这不视为错误——仪表盘仍应显示该趋势，
// 处于"待分析"状态。
func (s *TrendService) GetTrendDetail(ctx context.Context, id string) (*models.TrendDetail, error) {
	trend, err := s.repo.GetTrendByID(id)
	if err != nil {
		return nil, ErrTrendNotFound
	}

	signals, err := s.repo.GetSignalHistory(id)
	if err != nil {
		return nil, fmt.Errorf("get signal history: %w", err)
	}

	analysis, err := s.repo.GetAnalysisResult(id)
	if err != nil {
		analysis = nil
	}

	return &models.TrendDetail{
		Trend:          *trend,
		AnalysisResult: analysis,
		SignalHistory:  signals,
	}, nil
}

func (s *TrendService) GetTopRising(ctx context.Context, limit int) ([]models.Trend, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	return s.repo.GetTopRisingTrends(limit)
}

// HealthCheck 验证数据库是否可连接。
// 被 /health 端点和编排器（Kubernetes 等）使用，用于判断服务
// 是否真正可用，而不仅仅是进程在运行。
func (s *TrendService) HealthCheck(ctx context.Context) error {
	return s.repo.Ping()
}

// IsInitialized 检查数据库是否包含趋势数据。
// 在启动时用于决定是否运行导入管线。
func (s *TrendService) IsInitialized() (bool, error) {
	return s.repo.HasData()
}
