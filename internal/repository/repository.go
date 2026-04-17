// Package repository 提供对 SQLite 的数据访问。
// 所有 SQL 内联编写（不使用 ORM），因为查询集小而稳定，
// 且 ORM 会遮蔽实际执行的 SQL——这在调优索引或诊断慢查询时很关键。
package repository

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/ruoyu-ma/trendpulse/pkg/models"

	_ "github.com/mattn/go-sqlite3"
)

// Repository 封装单个 SQLite 连接。
// SQLite 是单写模型，因此 MaxOpenConns 设为 1 以避免并发 goroutine
// 产生 "database is locked" 错误。在生产环境（MySQL/PostgreSQL）中，
// 这个 repository 接口可以复用连接池。
type Repository struct {
	db *sql.DB
}

func New(dbPath string) (*Repository, error) {
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}

	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	// SQLite 使用文件级锁。MaxOpenConns > 1 会在并发写入时导致
	// "database is locked"。对于读多写少的场景可以通过 WAL 模式放宽，
	// 但 MVP 阶段设为 1 最安全。
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(time.Hour)

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping database: %w", err)
	}

	return &Repository{db: db}, nil
}

// InitSchema 应用 schema.sql 中的 DDL。
// 所有 CREATE TABLE 使用 IF NOT EXISTS，因此每次启动调用都是安全的——
// 如果 schema 已存在则是空操作。
func (r *Repository) InitSchema(schemaPath string) error {
	schema, err := os.ReadFile(schemaPath)
	if err != nil {
		return fmt.Errorf("read schema: %w", err)
	}

	_, err = r.db.Exec(string(schema))
	return err
}

func (r *Repository) Close() error {
	return r.db.Close()
}

// SaveTrend 按 ID 对趋势进行 upsert。
// 使用 INSERT OR REPLACE 而非 INSERT，因为同一趋势可能被多次导入
// （如 --force-ingest），我们希望最新的元数据覆盖旧的。趋势 ID 是
// 数据源的自然键。
func (r *Repository) SaveTrend(t models.Trend) error {
	catJSON, _ := json.Marshal(t.Category)
	_, err := r.db.Exec(
		`INSERT OR REPLACE INTO trends (id, name, type, category, region, first_seen, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.Name, t.Type, string(catJSON), t.Region, t.FirstSeen, time.Now(),
	)
	return err
}

// SaveSignalDataPoint 插入信号数据点，静默跳过重复项。
// INSERT OR IGNORE 与 schema.sql 中的 UNIQUE(trend_id, timestamp)
// 约束配对。这使得导入操作幂等：运行两次与运行一次结果相同。
func (r *Repository) SaveSignalDataPoint(s models.SignalDataPoint) error {
	_, err := r.db.Exec(
		`INSERT OR IGNORE INTO signal_data_points (trend_id, timestamp, usage_count, unique_creators, avg_views)
		 VALUES (?, ?, ?, ?, ?)`,
		s.TrendID, s.Timestamp, s.UsageCount, s.UniqueCreators, s.AvgViews,
	)
	return err
}

// SaveAnalysisResult 对趋势的计算结果进行 upsert。
// 每个趋势在任何时刻只有一条分析结果，由 schema 中 trend_id 的
// UNIQUE 约束保证。
func (r *Repository) SaveAnalysisResult(result models.TrendAnalysisResult) error {
	_, err := r.db.Exec(
		`INSERT OR REPLACE INTO trend_analysis_results
		 (trend_id, lifecycle_stage, burst_score, growth_rate, creator_diversity_score, velocity_score, analyzed_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		result.TrendID, result.LifecycleStage, result.BurstScore,
		result.GrowthRate, result.CreatorDiversityScore, result.VelocityScore, time.Now(),
	)
	return err
}

func (r *Repository) GetAllTrends() ([]models.Trend, error) {
	rows, err := r.db.Query(`SELECT id, name, type, category, region, first_seen FROM trends ORDER BY first_seen DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var trends []models.Trend
	for rows.Next() {
		var t models.Trend
		var catJSON string
		if err := rows.Scan(&t.ID, &t.Name, &t.Type, &catJSON, &t.Region, &t.FirstSeen); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(catJSON), &t.Category)
		trends = append(trends, t)
	}
	return trends, rows.Err()
}

func (r *Repository) GetTrendByID(id string) (*models.Trend, error) {
	var t models.Trend
	var catJSON string
	err := r.db.QueryRow(
		`SELECT id, name, type, category, region, first_seen FROM trends WHERE id = ?`, id,
	).Scan(&t.ID, &t.Name, &t.Type, &catJSON, &t.Region, &t.FirstSeen)
	if err != nil {
		return nil, err
	}
	json.Unmarshal([]byte(catJSON), &t.Category)
	return &t, nil
}

// GetSignalHistory 返回趋势的所有信号数据点，按时间排序。
// 分析器期望数据按时间顺序排列；在这里排序（而非在 analyzer 中）
// 是为了保持分析器的纯粹性，使其无需数据库即可测试。
func (r *Repository) GetSignalHistory(trendID string) ([]models.SignalDataPoint, error) {
	rows, err := r.db.Query(
		`SELECT id, trend_id, timestamp, usage_count, unique_creators, avg_views
		 FROM signal_data_points WHERE trend_id = ? ORDER BY timestamp`, trendID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var signals []models.SignalDataPoint
	for rows.Next() {
		var s models.SignalDataPoint
		if err := rows.Scan(&s.ID, &s.TrendID, &s.Timestamp, &s.UsageCount, &s.UniqueCreators, &s.AvgViews); err != nil {
			return nil, err
		}
		signals = append(signals, s)
	}
	return signals, rows.Err()
}

func (r *Repository) GetAnalysisResult(trendID string) (*models.TrendAnalysisResult, error) {
	var result models.TrendAnalysisResult
	err := r.db.QueryRow(
		`SELECT id, trend_id, lifecycle_stage, burst_score, growth_rate, creator_diversity_score, velocity_score, analyzed_at
		 FROM trend_analysis_results WHERE trend_id = ?`, trendID,
	).Scan(&result.ID, &result.TrendID, &result.LifecycleStage, &result.BurstScore, &result.GrowthRate, &result.CreatorDiversityScore, &result.VelocityScore, &result.AnalyzedAt)
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// GetTrendsByStage 按生命周期阶段过滤趋势，按爆发分数降序排列。
// 复合索引 idx_analysis_stage_score 使这个查询为 O(log n) 而非
// 全表扫描 + 排序。
func (r *Repository) GetTrendsByStage(stage models.LifecycleStage) ([]models.Trend, error) {
	rows, err := r.db.Query(
		`SELECT t.id, t.name, t.type, t.category, t.region, t.first_seen
		 FROM trends t
		 JOIN trend_analysis_results a ON t.id = a.trend_id
		 WHERE a.lifecycle_stage = ?
		 ORDER BY a.burst_score DESC`, stage,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var trends []models.Trend
	for rows.Next() {
		var t models.Trend
		var catJSON string
		if err := rows.Scan(&t.ID, &t.Name, &t.Type, &catJSON, &t.Region, &t.FirstSeen); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(catJSON), &t.Category)
		trends = append(trends, t)
	}
	return trends, rows.Err()
}

func (r *Repository) GetTopRisingTrends(limit int) ([]models.Trend, error) {
	rows, err := r.db.Query(
		`SELECT t.id, t.name, t.type, t.category, t.region, t.first_seen
		 FROM trends t
		 JOIN trend_analysis_results a ON t.id = a.trend_id
		 ORDER BY a.burst_score DESC
		 LIMIT ?`, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var trends []models.Trend
	for rows.Next() {
		var t models.Trend
		var catJSON string
		if err := rows.Scan(&t.ID, &t.Name, &t.Type, &catJSON, &t.Region, &t.FirstSeen); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(catJSON), &t.Category)
		trends = append(trends, t)
	}
	return trends, rows.Err()
}

// HasData 检查数据库中是否已有趋势数据。
// 在启动时用于决定是否运行导入管线。简单的 COUNT(*) 就够了，
// 因为我们只关心存在性而非精确数量。
func (r *Repository) HasData() (bool, error) {
	var count int
	err := r.db.QueryRow(`SELECT COUNT(*) FROM trends`).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// Ping 验证数据库连接是否存活。
// 被 /health 端点使用，用于区分"应用在运行"和"应用真正能服务请求"。
func (r *Repository) Ping() error {
	return r.db.Ping()
}
