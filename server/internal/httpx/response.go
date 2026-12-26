// Package httpx 提供统一的 HTTP JSON 响应信封以及请求上下文元信息存取工具。
package httpx

import (
	"context"
	"encoding/json"
	"net/http"
)

// Envelope 是成功响应信封。
type Envelope struct {
	// Data 为业务响应主体数据。
	Data any `json:"data"`
	// Meta 为可选的附加元信息（如分页信息），为空时省略。
	Meta map[string]any `json:"meta,omitempty"`
}

// ErrorBody 是失败响应信封。
type ErrorBody struct {
	// Error 为具体的错误详情对象。
	Error ErrorDetail `json:"error"`
}

// ErrorDetail 描述一次 API 错误。
type ErrorDetail struct {
	// Code 为机器可读的错误码字符串。
	Code string `json:"code"`
	// Message 为面向调用方的错误说明文本。
	Message string `json:"message"`
	// RequestID 为关联本次请求的唯一标识，为空时省略。
	RequestID string `json:"request_id,omitempty"`
	// Details 为可选的结构化错误详情，为空时省略。
	Details any `json:"details,omitempty"`
}

// JSON 写出 JSON 响应。
func JSON(w http.ResponseWriter, status int, payload any) {
	// 设置 UTF-8 JSON 响应内容类型头。
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// 写入 HTTP 状态码。
	w.WriteHeader(status)
	// 将载荷序列化为 JSON 写入响应体，忽略编码/断连错误。
	_ = json.NewEncoder(w).Encode(payload)
}

// Data 写出成功信封。
func Data(w http.ResponseWriter, status int, data any) {
	// 使用 Envelope 包裹数据并输出 JSON 响应。
	JSON(w, status, Envelope{Data: data})
}

// Error 写出失败信封。
func Error(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	// 构造不带 Details 的错误信封并自动附上当前请求 ID。
	JSON(w, status, ErrorBody{Error: ErrorDetail{
		// 填充错误码。
		Code: code,
		// 按请求语言转换错误消息。
		Message: TranslateErrorMessage(r, message),
		// 从请求上下文或请求头读取请求 ID。
		RequestID: RequestIDFrom(r),
	}})
}

// ErrorWithDetails 写出带结构化 details（如 Secret Scanning 命中行号/规则）的失败信封。
func ErrorWithDetails(w http.ResponseWriter, r *http.Request, status int, code, message string, details any) {
	// 构造包含结构化 Details 的错误信封并自动附上当前请求 ID。
	JSON(w, status, ErrorBody{Error: ErrorDetail{
		// 填充错误码。
		Code: code,
		// 按请求语言转换错误消息。
		Message: TranslateErrorMessage(r, message),
		// 从请求上下文或请求头读取请求 ID。
		RequestID: RequestIDFrom(r),
		// 填充结构化附加详情。
		Details: details,
	}})
}

// requestIDKey 为上下文中保存请求 ID 的私有键类型，避免与其他包冲突。
type requestIDKey struct{}

// requestMetaKey 为上下文中保存请求元信息的私有键类型，避免与其他包冲突。
type requestMetaKey struct{}

// RequestMeta 保存跨中间件共享的请求日志元信息（不含敏感凭证）。
type RequestMeta struct {
	// UserID 为当前登录用户 ID；匿名请求为空。
	UserID string
	// UserRole 为当前登录用户角色；匿名请求为空。
	UserRole string
	// ClientIP 为解析得到的客户端 IP 地址。
	ClientIP string
	// Agent 为请求客户端的 User-Agent 摘要或原文。
	Agent string
}

// RequestIDFrom 读取请求 ID。
func RequestIDFrom(r *http.Request) string {
	// 请求对象为空时返回空串，避免空指针解引用。
	if r == nil {
		return ""
	}
	// 优先从请求上下文读取已注入的请求 ID。
	if value := RequestIDFromContext(r.Context()); value != "" {
		return value
	}
	// 上下文缺失时回退读取 X-Request-ID 请求头。
	return r.Header.Get("X-Request-ID")
}

// RequestIDFromContext 从上下文读取请求 ID。
func RequestIDFromContext(ctx context.Context) string {
	// 上下文为空时返回空串。
	if ctx == nil {
		return ""
	}
	// 使用私有键读取并安全断言为字符串，不存在或类型不符时返回零值空串。
	value, _ := ctx.Value(requestIDKey{}).(string)
	// 返回提取出的请求 ID。
	return value
}

// WithRequestID 把请求 ID 写入上下文。
func WithRequestID(r *http.Request, requestID string) *http.Request {
	// 取出当前请求关联的上下文。
	ctx := r.Context()
	// 写入请求 ID 并返回浅拷贝后的新请求对象。
	return r.WithContext(contextWithValue(ctx, requestIDKey{}, requestID))
}

// WithRequestMeta 写入可变请求元信息指针，供下游鉴权中间件回填用户信息。
func WithRequestMeta(r *http.Request, meta *RequestMeta) *http.Request {
	// 将 meta 指针存入请求上下文并返回新请求对象。
	return r.WithContext(contextWithValue(r.Context(), requestMetaKey{}, meta))
}

// RequestMetaFrom 读取请求元信息指针；不存在时返回 nil。
func RequestMetaFrom(r *http.Request) *RequestMeta {
	// 请求对象为空时直接返回 nil。
	if r == nil {
		return nil
	}
	// 委托上下文读取函数提取元信息指针。
	return RequestMetaFromContext(r.Context())
}

// RequestMetaFromContext 从上下文读取请求元信息指针；不存在时返回 nil。
func RequestMetaFromContext(ctx context.Context) *RequestMeta {
	// 上下文为空时直接返回 nil。
	if ctx == nil {
		return nil
	}
	// 使用私有键读取并安全断言为 *RequestMeta，不存在时返回 nil。
	meta, _ := ctx.Value(requestMetaKey{}).(*RequestMeta)
	// 返回提取出的元信息指针。
	return meta
}
