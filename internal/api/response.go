package api

import (
	"encoding/json"
	"net/http"

	"github.com/ruoyu-ma/trendpulse/pkg/models"
)

// respondJSON 是所有响应的统一入口。
// 先设置 Content-Type 再 WriteHeader，顺序不能颠倒——
// Go 的 http.ResponseWriter 在 WriteHeader 之后写入的 Header 会被忽略。
func respondJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(models.APIResponse{
		Code:    status,
		Message: http.StatusText(status),
		Data:    data,
	})
}

// respondError 返回错误响应。
// 与 respondJSON 分开是为了语义清晰，且错误响应不包含 Data 字段。
func respondError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(models.APIResponse{
		Code:    status,
		Message: message,
	})
}

func respondSuccess(w http.ResponseWriter, data interface{}) {
	respondJSON(w, http.StatusOK, data)
}
