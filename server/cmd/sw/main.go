// Package main 提供 SynapWiki 轻量命令行客户端（sw）入口。
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// main 解析子命令并通过 PAT 鉴权调用服务端 /mcp JSON-RPC 接口。
// 环境变量：
//   SYNAPWIKI_URL   服务端基础地址（例如 http://127.0.0.1:8080）
//   SYNAPWIKI_TOKEN 个人访问令牌（格式如 sw_pat_...）
func main() {
	// 至少需要一个子命令参数，缺失时打印用法并以退出码 2 结束
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	// 读取服务地址并去除末尾斜杠，便于拼接 /mcp 路径
	baseURL := strings.TrimRight(os.Getenv("SYNAPWIKI_URL"), "/")
	// 读取 PAT 并去除首尾空白
	token := strings.TrimSpace(os.Getenv("SYNAPWIKI_TOKEN"))
	// 缺少必要环境变量时向标准错误输出提示并退出
	if baseURL == "" || token == "" {
		fmt.Fprintln(os.Stderr, "SYNAPWIKI_URL and SYNAPWIKI_TOKEN are required")
		os.Exit(2)
	}

	// 提取子命令名称
	sub := os.Args[1]
	// 提取子命令后的参数切片
	args := os.Args[2:]
	var (
		// 要调用的 MCP 工具名称
		tool string
		// 传递给 MCP 工具的参数映射
		in map[string]any
	)
	// 根据子命令分发并构造对应的 MCP 工具名与输入参数
	switch sub {
	// 检索知识库内容
	case "search":
		// 校验查询词参数是否存在
		if len(args) < 1 {
			fmt.Fprintln(os.Stderr, "usage: sw search <query>")
			os.Exit(2)
		}
		// 绑定知识库检索工具
		tool = "kb_search"
		// 将所有参数拼成完整查询文本
		in = map[string]any{"query": strings.Join(args, " ")}
	// 向知识库提问（RAG 问答）
	case "ask":
		// 校验问题参数是否存在
		if len(args) < 1 {
			fmt.Fprintln(os.Stderr, "usage: sw ask <question>")
			os.Exit(2)
		}
		// 绑定知识库问答工具
		tool = "kb_ask"
		// 将所有参数拼成完整问题文本
		in = map[string]any{"question": strings.Join(args, " ")}
	// 快速记录一条收件箱内容
	case "inbox":
		// 校验文本参数是否存在
		if len(args) < 1 {
			fmt.Fprintln(os.Stderr, "usage: sw inbox <text>")
			os.Exit(2)
		}
		// 绑定收件箱写入工具
		tool = "kb_inbox_add"
		// 将所有参数拼成 Markdown 文本
		in = map[string]any{"content_md": strings.Join(args, " ")}
	// 将本地 Markdown 文件推送为指定空间下的新文档
	case "push":
		// 初始化 push 子命令专用参数集，解析出错时直接退出
		fs := flag.NewFlagSet("push", flag.ExitOnError)
		// 目标空间 UUID 参数
		spaceID := fs.String("space", "", "target space UUID")
		// 可选文档标题参数
		title := fs.String("title", "", "document title")
		// 文档类型参数，默认 tech_doc
		docType := fs.String("type", "tech_doc", "rfc|tech_doc|faq|blog")
		// 解析 push 子命令选项
		_ = fs.Parse(args)
		// 必须同时提供空间 UUID 与本地文件路径
		if *spaceID == "" || fs.NArg() < 1 {
			fmt.Fprintln(os.Stderr, "usage: sw push --space <uuid> [--title <t>] <file.md>")
			os.Exit(2)
		}
		// 读取本地待推送文件内容
		raw, err := os.ReadFile(fs.Arg(0))
		// 文件读取失败时打印错误并退出
		if err != nil {
			fmt.Fprintln(os.Stderr, "read file:", err)
			os.Exit(1)
		}
		// 优先使用命令行指定的标题
		docTitle := *title
		// 未指定标题时回退为文件路径字符串
		if docTitle == "" {
			docTitle = fs.Arg(0)
		}
		// 绑定文档创建工具
		tool = "kb_create_doc"
		// 组装文档创建所需参数
		in = map[string]any{"space_id": *spaceID, "title": docTitle, "doc_type": *docType, "content_md": string(raw)}
	// 提交学习打卡记录
	case "checkin":
		// 初始化 checkin 子命令专用参数集，解析出错时直接退出
		fs := flag.NewFlagSet("checkin", flag.ExitOnError)
		// 学习时长参数（单位：分钟），默认 30 分钟
		minutes := fs.Int("minutes", 30, "duration minutes")
		// 学习复盘 Markdown 备注参数
		note := fs.String("note", "", "reflection markdown")
		// 解析 checkin 子命令选项
		_ = fs.Parse(args)
		// 绑定打卡工具
		tool = "kb_checkin"
		// 组装打卡时长与备注参数
		in = map[string]any{"duration_minutes": *minutes, "reflection_md": *note}
	// 未识别的子命令输出帮助信息并以退出码 2 结束
	default:
		usage()
		os.Exit(2)
	}

	// 将 MCP JSON-RPC 2.0 请求体序列化为 JSON 字节
	payload, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      tool,
			"arguments": in,
		},
	})
	// 构造指向服务端 /mcp 端点的 HTTP POST 请求
	req, err := http.NewRequest(http.MethodPost, baseURL+"/mcp", bytes.NewReader(payload))
	// 请求构造失败时打印错误并退出
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// 设置 JSON 请求体类型头
	req.Header.Set("Content-Type", "application/json")
	// 设置 Bearer 鉴权请求头携带 PAT
	req.Header.Set("Authorization", "Bearer "+token)

	// 创建带 60 秒超时的 HTTP 客户端
	client := &http.Client{Timeout: 60 * time.Second}
	// 发起 HTTP 请求
	resp, err := client.Do(req)
	// 网络或连接失败时打印错误并退出
	if err != nil {
		fmt.Fprintln(os.Stderr, "request failed:", err)
		os.Exit(1)
	}
	// 函数退出前关闭响应体释放连接
	defer resp.Body.Close()
	// 读取完整响应体内容
	body, _ := io.ReadAll(resp.Body)
	// HTTP 状态码达到或超过 300 时视为调用失败，打印状态与响应内容后退出
	if resp.StatusCode >= 300 {
		fmt.Fprintf(os.Stderr, "HTTP %d: %s\n", resp.StatusCode, string(body))
		os.Exit(1)
	}
	// 将成功返回的 JSON-RPC 响应打印到标准输出
	fmt.Println(string(body))
}

// usage 向标准输出打印 sw 命令行的可用子命令与示例用法。
func usage() {
	// 输出工具标题
	fmt.Println("SynapWiki CLI (sw)")
	// 输出支持的子命令列表与参数格式
	fmt.Println("Commands: search <q> | ask <q> | inbox <text> | push --space <id> <file.md> | checkin --minutes 45 --note '...'")
}
