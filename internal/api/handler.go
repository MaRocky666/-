// Package api 处理 HTTP 路由、请求解析和响应格式化。
// 这一层是系统与外界的边界：它不关心数据如何存储或分析，
// 只负责将 HTTP 请求翻译为 service 层调用，并将结果编码为 JSON。
package api

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/ruoyu-ma/trendpulse/internal/service"
	"github.com/ruoyu-ma/trendpulse/pkg/models"
)

// maxLimit 限制了 /trends/rising 接口返回的最大趋势数。
// 不设上限的话，客户端传入 limit=999999 会导致全表扫描返回海量数据。
// 100 是经验值：足够展示 Top 趋势，又不会造成性能问题。
const maxLimit = 100

type Handler struct {
	svc *service.TrendService
}

func NewHandler(svc *service.TrendService) *Handler {
	return &Handler{svc: svc}
}

func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Get("/health", h.HealthCheck)
	r.Get("/trends", h.ListTrends)
	r.Get("/trends/rising", h.TopRising)
	r.Get("/trends/{id}", h.GetTrendDetail)
}

func (h *Handler) HealthCheck(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.HealthCheck(r.Context()); err != nil {
		respondError(w, http.StatusServiceUnavailable, "database connection failed")
		return
	}
	respondSuccess(w, map[string]string{"status": "ok"})
}

// ListTrends 返回趋势列表，支持按生命周期阶段过滤。
// 空列表返回 [] 而非 null，是为了让前端消费者无需处理 nil 分支——
// 统一的数组类型简化了 JSON 解码逻辑。
func (h *Handler) ListTrends(w http.ResponseWriter, r *http.Request) {
	stageStr := r.URL.Query().Get("stage")

	var stage *models.LifecycleStage
	if stageStr != "" {
		s := models.LifecycleStage(stageStr)
		switch s {
		case models.StageEmerging, models.StageRising, models.StagePeaking, models.StageDeclining:
			stage = &s
		default:
			respondError(w, http.StatusBadRequest, "invalid stage: must be emerging, rising, peaking, or declining")
			return
		}
	}

	trends, err := h.svc.ListTrends(r.Context(), stage)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to list trends")
		return
	}

	if trends == nil {
		trends = []models.Trend{}
	}

	respondSuccess(w, trends)
}

// GetTrendDetail 返回单个趋势的完整信息。
// 区分 ErrTrendNotFound（404）和其他错误（500），让客户端能判断
// 是资源不存在还是服务端故障。
func (h *Handler) GetTrendDetail(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		respondError(w, http.StatusBadRequest, "trend id is required")
		return
	}

	detail, err := h.svc.GetTrendDetail(r.Context(), id)
	if err != nil {
		if err == service.ErrTrendNotFound {
			respondError(w, http.StatusNotFound, err.Error())
			return
		}
		respondError(w, http.StatusInternalServerError, "failed to get trend detail")
		return
	}

	respondSuccess(w, detail)
}

// TopRising 返回爆发概率最高的趋势。
// limit 参数解析失败时静默使用默认值 10，而非返回 400——
// 这是容错设计：客户端传了非法值时，返回合理的默认结果比报错更友好。
func (h *Handler) TopRising(w http.ResponseWriter, r *http.Request) {
	limit := 10
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 {
			limit = n
		}
	}

	if limit > maxLimit {
		limit = maxLimit
	}

	trends, err := h.svc.GetTopRising(r.Context(), limit)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to get top rising trends")
		return
	}

	if trends == nil {
		trends = []models.Trend{}
	}

	respondSuccess(w, trends)
}
