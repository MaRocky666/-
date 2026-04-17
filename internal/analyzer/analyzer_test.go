package analyzer

import (
	"testing"
	"time"

	"github.com/ruoyu-ma/trendpulse/internal/config"
	"github.com/ruoyu-ma/trendpulse/pkg/models"
)

func TestAnalyzer_Analyze(t *testing.T) {
	cfg := config.AnalyzerConfig{
		Weights: config.AnalyzerWeights{
			GrowthRate:       0.40,
			CreatorDiversity: 0.35,
			Velocity:         0.25,
		},
		Thresholds: config.AnalyzerThresholds{
			EmergingMaxGrowth:     0.10,
			RisingMinGrowth:       0.10,
			RisingMaxGrowth:       0.25,
			PeakingMinGrowth:      0.25,
			PeakingVelocityThresh: -0.5,
			DecliningThreshold:    0.0,
		},
		Burst: config.BurstConfig{
			HighScoreThreshold: 70,
			LookbackHours:      6,
			MinDataPoints:      3,
		},
		SigmoidSteepness: 10.0,
	}

	tests := []struct {
		name           string
		signals        []models.SignalDataPoint
		wantStage      models.LifecycleStage
		wantScoreRange [2]float64
	}{
		{
			name: "rising trend - accelerating growth",
			signals: generateSignals([]int{
				1000, 1100, 1300, 1600, 2000, 2600, 3400, 4400, 5700, 7300,
				9300, 11700, 14600, 18000, 22000, 26600, 32000, 38200, 45200, 53200,
			}),
			wantStage:      models.StageRising,
			wantScoreRange: [2]float64{40, 100},
		},
		{
			name: "declining trend - steady decay",
			signals: generateSignals([]int{
				50000, 45000, 40000, 35000, 30000, 25000, 20000, 15000, 10000, 8000,
				6000, 5000, 4000, 3000, 2500, 2000, 1500, 1000, 800, 500,
			}),
			wantStage:      models.StageDeclining,
			wantScoreRange: [2]float64{0, 30},
		},
		{
			name: "peaking trend - growth then plateau",
			signals: generateSignals([]int{
				5000, 8000, 12000, 18000, 25000, 35000, 45000, 55000, 60000, 62000,
				63000, 62500, 61000, 59000, 57000, 55000, 52000, 50000, 48000, 45000,
			}),
			wantStage:      models.StagePeaking,
			wantScoreRange: [2]float64{0, 60},
		},
		{
			name: "emerging trend - low but growing",
			signals: generateSignals([]int{
				1000, 1005, 1010, 1015, 1020, 1025, 1030, 1035, 1040, 1045,
				1050, 1055, 1060, 1065, 1070, 1075, 1080, 1085, 1090, 1095,
			}),
			wantStage:      models.StageEmerging,
			wantScoreRange: [2]float64{0, 60},
		},
		{
			name: "insufficient data points",
			signals: generateSignals([]int{
				1000, 2000,
			}),
			wantStage:      models.StageEmerging,
			wantScoreRange: [2]float64{0, 0},
		},
		{
			name: "flat trend - no growth",
			signals: generateSignals([]int{
				5000, 5000, 5000, 5000, 5000, 5000, 5000, 5000, 5000, 5000,
				5000, 5000, 5000, 5000, 5000, 5000, 5000, 5000, 5000, 5000,
			}),
			wantStage:      models.StageEmerging,
			wantScoreRange: [2]float64{0, 30},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := New(cfg)

			result, err := a.Analyze(tt.signals)
			if err != nil {
				t.Fatalf("Analyze() error = %v", err)
			}

			if result.LifecycleStage != tt.wantStage {
				t.Errorf("LifecycleStage = %v, want %v", result.LifecycleStage, tt.wantStage)
			}

			if result.BurstScore < tt.wantScoreRange[0] || result.BurstScore > tt.wantScoreRange[1] {
				t.Errorf("BurstScore = %v, want in range [%v, %v]",
					result.BurstScore, tt.wantScoreRange[0], tt.wantScoreRange[1])
			}

			if result.BurstScore < 0 || result.BurstScore > 100 {
				t.Errorf("BurstScore out of bounds: %v", result.BurstScore)
			}
		})
	}
}

func TestAnalyzer_ClassifyLifecycle(t *testing.T) {
	cfg := config.AnalyzerConfig{
		Thresholds: config.AnalyzerThresholds{
			EmergingMaxGrowth:     0.10,
			RisingMinGrowth:       0.10,
			RisingMaxGrowth:       0.25,
			PeakingMinGrowth:      0.25,
			PeakingVelocityThresh: -0.5,
			DecliningThreshold:    0.0,
		},
		SigmoidSteepness: 10.0,
	}

	tests := []struct {
		name       string
		growthRate float64
		velocity   float64
		want       models.LifecycleStage
	}{
		{"negative growth -> declining", -0.15, -0.2, models.StageDeclining},
		{"zero growth -> declining", 0.0, 0.0, models.StageEmerging},
		{"low positive growth -> emerging", 0.05, 0.1, models.StageEmerging},
		{"moderate growth + positive velocity -> rising", 0.15, 0.3, models.StageRising},
		{"high growth + positive velocity -> rising", 0.35, 0.2, models.StageRising},
		{"high growth + negative velocity -> peaking", 0.30, -0.6, models.StagePeaking},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := New(cfg)
			got := a.classifyLifecycle(tt.growthRate, tt.velocity)
			if got != tt.want {
				t.Errorf("classifyLifecycle(%v, %v) = %v, want %v",
					tt.growthRate, tt.velocity, got, tt.want)
			}
		})
	}
}

func TestAnalyzer_CalculateBurstScore(t *testing.T) {
	cfg := config.AnalyzerConfig{
		Weights: config.AnalyzerWeights{
			GrowthRate:       0.40,
			CreatorDiversity: 0.35,
			Velocity:         0.25,
		},
		Thresholds: config.AnalyzerThresholds{
			PeakingVelocityThresh: -0.5,
		},
		SigmoidSteepness: 10.0,
	}

	tests := []struct {
		name             string
		growthRate       float64
		creatorDiversity float64
		velocity         float64
		wantMin          float64
		wantMax          float64
	}{
		{"all zeros", 0, 0, 0, 0, 20},
		{"all max", 1.0, 1.0, 1.0, 95, 100},
		{"high growth only", 1.0, 0, 0, 45, 60},
		{"high diversity only", 0, 1.0, 0, 30, 50},
		{"high velocity only", 0, 0, 1.0, 20, 30},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := New(cfg)
			score := a.calculateBurstScore(tt.growthRate, tt.creatorDiversity, tt.velocity)

			if score < tt.wantMin || score > tt.wantMax {
				t.Errorf("burstScore(%v, %v, %v) = %v, want in [%v, %v]",
					tt.growthRate, tt.creatorDiversity, tt.velocity, score, tt.wantMin, tt.wantMax)
			}
		})
	}
}

func generateSignals(usageCounts []int) []models.SignalDataPoint {
	signals := make([]models.SignalDataPoint, len(usageCounts))
	baseTime := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)

	for i, count := range usageCounts {
		signals[i] = models.SignalDataPoint{
			TrendID:        "test_trend",
			Timestamp:      baseTime.Add(time.Duration(i) * time.Hour),
			UsageCount:     count,
			UniqueCreators: count / 4,
			AvgViews:       count * 8,
		}
	}

	return signals
}
