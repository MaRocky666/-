package ingestor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/ruoyu-ma/trendpulse/pkg/models"
)

// MockSource 从预生成的 JSON 文件读取种子数据。
// 它实现了 SignalSource，使系统其余部分将其与真实 API 源等同对待。
// Name() 返回 "mock-tiktok" 是为了在日志中与未来源（如 "instagram-reels"）区分。
type MockSource struct {
	dataPath string
}

func NewMockSource(dataPath string) *MockSource {
	return &MockSource{dataPath: dataPath}
}

func (m *MockSource) Name() string {
	return "mock-tiktok"
}

type seedData struct {
	Trends  []models.Trend           `json:"trends"`
	Signals []models.SignalDataPoint `json:"signals"`
}

func (m *MockSource) FetchTrends(ctx context.Context) ([]models.Trend, error) {
	data, err := m.loadSeedData()
	if err != nil {
		return nil, fmt.Errorf("load seed data: %w", err)
	}
	return data.Trends, nil
}

// FetchSignals 按 trend_id 过滤扁平信号列表。
// 在真实源中这会是分页 API 调用。内存过滤是 O(n) 但 n 很小（约 576 点），
// 所以不需要索引。
func (m *MockSource) FetchSignals(ctx context.Context, trendID string) ([]models.SignalDataPoint, error) {
	data, err := m.loadSeedData()
	if err != nil {
		return nil, fmt.Errorf("load seed data: %w", err)
	}

	var signals []models.SignalDataPoint
	for _, s := range data.Signals {
		if s.TrendID == trendID {
			signals = append(signals, s)
		}
	}
	return signals, nil
}

func (m *MockSource) loadSeedData() (*seedData, error) {
	f, err := os.Open(m.dataPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var data seedData
	if err := json.NewDecoder(f).Decode(&data); err != nil {
		return nil, err
	}
	return &data, nil
}

// GenerateSeedData 创建覆盖全部四个生命周期阶段的合成趋势数据。
// 每个趋势遵循确定性数学模式（线性增长、指数增长、钟形曲线、指数衰减），
// 使分析器测试可复现——没有随机性意味着没有 flaky 测试。
//
// 这些模式刻意不完美（不是纯数学曲线），以模拟分析器必须优雅处理的
// 真实世界噪声数据。
func GenerateSeedData(path string, trendCount, hoursPerTrend int) error {
	trendTemplates := []struct {
		Name     string
		Type     string
		Category []string
		Region   string
		Pattern  string
	}{
		{"#穿搭挑战", "hashtag", []string{"时尚", "生活"}, "cn", "rising"},
		{"#AI绘画", "hashtag", []string{"科技", "艺术"}, "cn", "emerging"},
		{"#夏日饮品", "hashtag", []string{"美食", "生活"}, "cn", "peaking"},
		{"#健身打卡", "hashtag", []string{"健康", "运动"}, "cn", "declining"},
		{"#宠物日常", "hashtag", []string{"宠物", "生活"}, "cn", "rising"},
		{"#旅行vlog", "hashtag", []string{"旅行", "视频"}, "cn", "emerging"},
		{"#职场干货", "hashtag", []string{"职场", "教育"}, "cn", "peaking"},
		{"#音乐翻唱", "hashtag", []string{"音乐", "娱乐"}, "cn", "declining"},
	}

	if trendCount > len(trendTemplates) {
		trendCount = len(trendTemplates)
	}

	var trends []models.Trend
	var signals []models.SignalDataPoint

	baseTime := time.Date(2026, 4, 10, 0, 0, 0, 0, time.UTC)

	for i := 0; i < trendCount; i++ {
		tmpl := trendTemplates[i]
		trendID := fmt.Sprintf("trend_%03d", i+1)
		firstSeen := baseTime.Add(-time.Duration(i*24) * time.Hour)

		trends = append(trends, models.Trend{
			ID:        trendID,
			Name:      tmpl.Name,
			Type:      tmpl.Type,
			Category:  tmpl.Category,
			Region:    tmpl.Region,
			FirstSeen: firstSeen,
		})

		for h := 0; h < hoursPerTrend; h++ {
			ts := baseTime.Add(-time.Duration(hoursPerTrend-1-h) * time.Hour)
			metrics := generateMetrics(tmpl.Pattern, h, hoursPerTrend)

			signals = append(signals, models.SignalDataPoint{
				TrendID:        trendID,
				Timestamp:      ts,
				UsageCount:     metrics.UsageCount,
				UniqueCreators: metrics.UniqueCreators,
				AvgViews:       metrics.AvgViews,
			})
		}
	}

	data := seedData{Trends: trends, Signals: signals}

	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	return enc.Encode(data)
}

type metrics struct {
	UsageCount     int
	UniqueCreators int
	AvgViews       int
}

// generateMetrics 为给定生命周期模式生成合成信号值。
// UsageCount、UniqueCreators 和 AvgViews 之间的比率保持一致
// （上升期趋势约为 1:0.25:8），使分析器的创作者多样性指标
// 产生有意义的结果。
func generateMetrics(pattern string, hour, totalHours int) metrics {
	progress := float64(hour) / float64(totalHours)

	switch pattern {
	case "emerging":
		// 缓慢线性增长：起点低，几乎不可察觉
		base := 500
		growth := int(float64(base) * (1 + progress*0.5))
		return metrics{
			UsageCount:     growth,
			UniqueCreators: growth / 4,
			AvgViews:       growth * 8,
		}
	case "rising":
		// 二次增长：加速采用曲线
		base := 2000
		growth := int(float64(base) * (1 + progress*2.0 + progress*progress*1.5))
		return metrics{
			UsageCount:     growth,
			UniqueCreators: growth / 3,
			AvgViews:       growth * 10,
		}
	case "peaking":
		// 钟形曲线：快速上升到平台期，然后逐渐下降
		base := 15000
		peak := float64(base) * (1 + 0.3*(1-progress))
		if progress > 0.7 {
			peak = float64(base) * (1 - (progress-0.7)*2)
		}
		return metrics{
			UsageCount:     int(peak),
			UniqueCreators: int(peak) / 5,
			AvgViews:       int(peak) * 6,
		}
	case "declining":
		// 线性衰减：动量持续流失
		base := 10000
		decay := int(float64(base) * (1 - progress*0.8))
		return metrics{
			UsageCount:     decay,
			UniqueCreators: decay / 6,
			AvgViews:       decay * 5,
		}
	default:
		return metrics{
			UsageCount:     1000,
			UniqueCreators: 200,
			AvgViews:       8000,
		}
	}
}
