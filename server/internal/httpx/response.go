package httpx

import (
	"context"
	"encoding/json"
	"net/http"
)

// Envelope 是成功响应信封。
type Envelope struct {
	Data any            `json:"data"`
	Meta map[string]any `json:"meta,omitempty"`
}

// ErrorBody 是失败响应信封。
type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

// ErrorDetail 描述一次 API 错误。
type ErrorDetail struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
	Details   any    `json:"details,omitempty"`
}

// JSON 写出 JSON 响应。
func JSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// Data 写出成功信封。
func Data(w http.ResponseWriter, status int, data any) {
	JSON(w, status, Envelope{Data: data})
}

// Error 写出失败信封。
func Error(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	JSON(w, status, ErrorBody{Error: ErrorDetail{
		Code:      code,
		Message:   message,
		RequestID: RequestIDFrom(r),
	}})
}

// ErrorWithDetails 写出带结构化 details（如 Secret Scanning 命中行号/规则）的失败信封。
func ErrorWithDetails(w http.ResponseWriter, r *http.Request, status int, code, message string, details any) {
	JSON(w, status, ErrorBody{Error: ErrorDetail{
		Code:      code,
		Message:   message,
		RequestID: RequestIDFrom(r),
		Details:   details,
	}})
}

type requestIDKey struct{}
type requestMetaKey struct{}

// RequestMeta 保存跨中间件共享的请求日志元信息（不含敏感凭证）。
type RequestMeta struct {
	UserID   string
	UserRole string
	ClientIP string
	Agent    string
}

// RequestIDFrom 读取请求 ID。
func RequestIDFrom(r *http.Request) string {
	if r == nil {
		return ""
	}
	if value := RequestIDFromContext(r.Context()); value != "" {
		return value
	}
	return r.Header.Get("X-Request-ID")
}

// RequestIDFromContext 从上下文读取请求 ID。
func RequestIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	value, _ := ctx.Value(requestIDKey{}).(string)
	return value
}

// WithRequestID 把请求 ID 写入上下文。
func WithRequestID(r *http.Request, requestID string) *http.Request {
	ctx := r.Context()
	return r.WithContext(contextWithValue(ctx, requestIDKey{}, requestID))
}

// WithRequestMeta 写入可变请求元信息指针，供下游鉴权中间件回填用户信息。
func WithRequestMeta(r *http.Request, meta *RequestMeta) *http.Request {
	return r.WithContext(contextWithValue(r.Context(), requestMetaKey{}, meta))
}

// RequestMetaFrom 读取请求元信息指针；不存在时返回 nil。
func RequestMetaFrom(r *http.Request) *RequestMeta {
	if r == nil {
		return nil
	}
	return RequestMetaFromContext(r.Context())
}

// RequestMetaFromContext 从上下文读取请求元信息指针；不存在时返回 nil。
func RequestMetaFromContext(ctx context.Context) *RequestMeta {
	if ctx == nil {
		return nil
	}
	meta, _ := ctx.Value(requestMetaKey{}).(*RequestMeta)
	return meta
}
