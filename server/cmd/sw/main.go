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

// SynapWiki CLI (`sw`): lightweight client talking to /mcp (PAT auth).
// Env:
//   SYNAPWIKI_URL   (e.g. http://127.0.0.1:8080)
//   SYNAPWIKI_TOKEN (sw_pat_...)
func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	baseURL := strings.TrimRight(os.Getenv("SYNAPWIKI_URL"), "/")
	token := strings.TrimSpace(os.Getenv("SYNAPWIKI_TOKEN"))
	if baseURL == "" || token == "" {
		fmt.Fprintln(os.Stderr, "SYNAPWIKI_URL and SYNAPWIKI_TOKEN are required")
		os.Exit(2)
	}

	sub := os.Args[1]
	args := os.Args[2:]
	var (
		tool string
		in   map[string]any
	)
	switch sub {
	case "search":
		if len(args) < 1 {
			fmt.Fprintln(os.Stderr, "usage: sw search <query>")
			os.Exit(2)
		}
		tool = "kb_search"
		in = map[string]any{"query": strings.Join(args, " ")}
	case "ask":
		if len(args) < 1 {
			fmt.Fprintln(os.Stderr, "usage: sw ask <question>")
			os.Exit(2)
		}
		tool = "kb_ask"
		in = map[string]any{"question": strings.Join(args, " ")}
	case "inbox":
		if len(args) < 1 {
			fmt.Fprintln(os.Stderr, "usage: sw inbox <text>")
			os.Exit(2)
		}
		tool = "kb_inbox_add"
		in = map[string]any{"content_md": strings.Join(args, " ")}
	case "push":
		fs := flag.NewFlagSet("push", flag.ExitOnError)
		spaceID := fs.String("space", "", "target space UUID")
		title := fs.String("title", "", "document title")
		docType := fs.String("type", "tech_doc", "rfc|tech_doc|faq|blog")
		_ = fs.Parse(args)
		if *spaceID == "" || fs.NArg() < 1 {
			fmt.Fprintln(os.Stderr, "usage: sw push --space <uuid> [--title <t>] <file.md>")
			os.Exit(2)
		}
		raw, err := os.ReadFile(fs.Arg(0))
		if err != nil {
			fmt.Fprintln(os.Stderr, "read file:", err)
			os.Exit(1)
		}
		docTitle := *title
		if docTitle == "" {
			docTitle = fs.Arg(0)
		}
		tool = "kb_create_doc"
		in = map[string]any{"space_id": *spaceID, "title": docTitle, "doc_type": *docType, "content_md": string(raw)}
	case "checkin":
		fs := flag.NewFlagSet("checkin", flag.ExitOnError)
		minutes := fs.Int("minutes", 30, "duration minutes")
		note := fs.String("note", "", "reflection markdown")
		_ = fs.Parse(args)
		tool = "kb_checkin"
		in = map[string]any{"duration_minutes": *minutes, "reflection_md": *note}
	default:
		usage()
		os.Exit(2)
	}

	payload, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      tool,
			"arguments": in,
		},
	})
	req, err := http.NewRequest(http.MethodPost, baseURL+"/mcp", bytes.NewReader(payload))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, "request failed:", err)
		os.Exit(1)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		fmt.Fprintf(os.Stderr, "HTTP %d: %s\n", resp.StatusCode, string(body))
		os.Exit(1)
	}
	fmt.Println(string(body))
}

func usage() {
	fmt.Println("SynapWiki CLI (sw)")
	fmt.Println("Commands: search <q> | ask <q> | inbox <text> | push --space <id> <file.md> | checkin --minutes 45 --note '...'")
}
