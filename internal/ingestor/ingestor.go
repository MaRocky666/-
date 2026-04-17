// Package ingestor 定义数据导入管线。
// SignalSource 接口是核心抽象：它将"数据从哪来"与"数据怎么用"解耦。
// 新增数据源（Instagram Reels、Twitter 趋势）只需实现这个接口——
// 不需要修改分析器或仓库层。
package ingestor

import (
	"context"

	"github.com/ruoyu-ma/trendpulse/pkg/models"
)

// SignalSource 是任何趋势数据提供者的契约。
// 两方法拆分（FetchTrends + FetchSignals）反映了外部平台的典型 API 模式：
// 先列出可用趋势，再逐个获取时间序列数据。这避免了将所有趋势的所有
// 信号数据一次性加载到内存中。
type SignalSource interface {
	Name() string
	FetchTrends(ctx context.Context) ([]models.Trend, error)
	FetchSignals(ctx context.Context, trendID string) ([]models.SignalDataPoint, error)
}

// Ingestor 编排从一个或多个源获取数据。
// 刻意设计为顺序执行（非并发），因为 MVP 数据量很小（约 576 个数据点）。
// 对于生产级导入，每个源可以在独立 goroutine 中用 errgroup 并发获取。
type Ingestor struct {
	sources []SignalSource
}

func New(sources ...SignalSource) *Ingestor {
	return &Ingestor{sources: sources}
}

func (i *Ingestor) Register(source SignalSource) {
	i.sources = append(i.sources, source)
}

// IngestAll 从所有注册源获取趋势及其信号。
// 返回扁平化的切片，让调用方（service 层）可以在单次类事务批量中持久化。
// 任何源的错误都会中止整个导入——部分数据会产生错误的分析结果。
func (i *Ingestor) IngestAll(ctx context.Context) ([]models.Trend, []models.SignalDataPoint, error) {
	var allTrends []models.Trend
	var allSignals []models.SignalDataPoint

	for _, src := range i.sources {
		trends, err := src.FetchTrends(ctx)
		if err != nil {
			return nil, nil, err
		}

		for _, t := range trends {
			signals, err := src.FetchSignals(ctx, t.ID)
			if err != nil {
				return nil, nil, err
			}
			allTrends = append(allTrends, t)
			allSignals = append(allSignals, signals...)
		}
	}

	return allTrends, allSignals, nil
}
