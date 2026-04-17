// TrendPulse 趋势分析引擎的入口。
// 职责：组装依赖、管理生命周期、处理启动/关闭流程。
// 业务逻辑全部委托给 internal 包，main.go 只负责接线。
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/ruoyu-ma/trendpulse/internal/analyzer"
	"github.com/ruoyu-ma/trendpulse/internal/api"
	"github.com/ruoyu-ma/trendpulse/internal/config"
	"github.com/ruoyu-ma/trendpulse/internal/ingestor"
	"github.com/ruoyu-ma/trendpulse/internal/repository"
	"github.com/ruoyu-ma/trendpulse/internal/service"
)

func main() {
	configPath := flag.String("config", "config.yaml", "path to config file")
	generateSeed := flag.Bool("gen-seed", false, "generate seed data and exit")
	forceIngest := flag.Bool("force-ingest", false, "force re-ingest data even if already initialized")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	if *generateSeed {
		if err := ingestor.GenerateSeedData(cfg.Seed.OutputPath, cfg.Seed.TrendCount, cfg.Seed.HoursPerTrend); err != nil {
			log.Fatalf("generate seed data: %v", err)
		}
		fmt.Printf("Seed data generated: %s\n", cfg.Seed.OutputPath)
		return
	}

	// 种子数据不存在时自动生成。将生成逻辑放在这里而非 repository 层，
	// 是因为种子数据是开发/演示工具，不属于数据访问层的职责。
	if _, err := os.Stat(cfg.Seed.OutputPath); os.IsNotExist(err) {
		fmt.Println("Seed data not found, generating...")
		if err := ingestor.GenerateSeedData(cfg.Seed.OutputPath, cfg.Seed.TrendCount, cfg.Seed.HoursPerTrend); err != nil {
			log.Fatalf("generate seed data: %v", err)
		}
	}

	repo, err := repository.New(cfg.Database.Path)
	if err != nil {
		log.Fatalf("init repository: %v", err)
	}
	defer repo.Close()

	if err := repo.InitSchema("schema.sql"); err != nil {
		log.Fatalf("init schema: %v", err)
	}

	mockSource := ingestor.NewMockSource(cfg.Seed.OutputPath)
	ing := ingestor.New(mockSource)
	anlz := analyzer.New(cfg.Analyzer)
	svc := service.New(repo, ing, anlz)

	// 幂等启动：检查数据库是否已有数据。
	// 首次启动时导入数据；后续启动跳过导入，避免重复插入。
	// 使用 --force-ingest 可以强制重新导入（如更新种子数据后）。
	initialized, err := svc.IsInitialized()
	if err != nil {
		log.Fatalf("check initialization status: %v", err)
	}

	if !initialized || *forceIngest {
		fmt.Println("Initializing data...")
		// 导入操作有 30 秒超时，防止外部数据源响应慢导致服务永远无法启动。
		ingestCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		if err := svc.Ingest(ingestCtx); err != nil {
			log.Fatalf("ingest data: %v", err)
		}
		fmt.Println("Data ingested and analyzed successfully")
	} else {
		fmt.Println("Data already initialized, skipping ingest (use --force-ingest to re-ingest)")

		// 数据已存在时，在后台刷新分析结果。
		// 这确保重启后评分数据是最新的，同时不阻塞 HTTP 服务启动。
		go func() {
			analyzeCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := svc.AnalyzeAll(analyzeCtx); err != nil {
				fmt.Printf("Background analysis refresh failed: %v\n", err)
			}
		}()
	}

	handler := api.NewHandler(svc)

	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	// Timeout 中间件为每个请求设置 60 秒上限，防止慢查询耗尽连接。
	r.Use(middleware.Timeout(60 * time.Second))

	handler.RegisterRoutes(r)

	addr := fmt.Sprintf(":%d", cfg.Server.Port)
	srv := &http.Server{
		Addr:         addr,
		Handler:      r,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
	}

	go func() {
		fmt.Printf("TrendPulse server starting on http://localhost%s\n", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	// 优雅关闭：捕获 SIGINT/SIGTERM，给正在处理的请求 5 秒完成时间。
	// 这对于生产环境很重要——直接 kill 会导致客户端收到连接重置错误。
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	fmt.Println("\nShutting down server...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Fatalf("server forced to shutdown: %v", err)
	}

	fmt.Println("Server exited")
}
