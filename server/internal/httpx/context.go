// 文件 context.go 封装包内统一的 context 键值写入辅助函数。

package httpx

import "context"

// contextWithValue 返回携带指定键值的新上下文，供同包请求元信息辅助函数复用。
func contextWithValue(ctx context.Context, key, value any) context.Context {
	// 基于传入上下文派生携带 key/value 的子上下文。
	return context.WithValue(ctx, key, value)
}
