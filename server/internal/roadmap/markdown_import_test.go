// 本文件测试路线图 Markdown 导入。
package roadmap

import (
	"bytes"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const sampleAIAgentRoadmap = `# AI Agent 阶段性学习路线清单

> **核心原则**：Agent 入门别一上来就啃 LangChain、LangGraph、CrewAI，太耗心血。建议遵循「**主线课三选一精读 + 手写一个底层循环 + 跑通 2 个实战项目**」的节奏逐项推进。
>
> **总预计耗时**：核心必学路径约 **60–80 小时**（按每周投入 8–10 小时计算，约 **8 周**可完成从入门到工程落地；选修内容可按需拓展）。

---

## 阶段一：零基础补齐与主线入门（预计 20–25 小时）

- [ ] **Agent-Learning-Hub（建立全局认知）** · ⏱️ 预计耗时：2 小时
  - 简介：先浏览 Agent 学习路线与资料库，明确整体知识图谱和主攻方向。
  - 仓库：[datawhalechina/Agent-Learning-Hub](https://github.com/datawhalechina/Agent-Learning-Hub)

- [ ] **Generative AI for Beginners（零基础选修）** · ⏱️ 预计耗时：8–10 小时（选修）
  - 简介：微软官方 21 课，适合完全零基础补齐生成式 AI 与大模型常识。
  - 仓库：[microsoft/generative-ai-for-beginners](https://github.com/microsoft/generative-ai-for-beginners)

- [ ] **llm-cookbook（应用基础选修）** · ⏱️ 预计耗时：6–8 小时（选修）
  - 简介：吴恩达大模型系列课程中文版，补齐 Prompt、RAG 与 LLM 应用开发基础。
  - 仓库：[datawhalechina/llm-cookbook](https://github.com/datawhalechina/llm-cookbook)

- [ ] **happy-llm（底层原理选修）** · ⏱️ 预计耗时：15–20 小时（选修）
  - 简介：适合想系统补充大模型原理、训练与推理基础的同学。
  - 仓库：[datawhalechina/happy-llm](https://github.com/datawhalechina/happy-llm)

- [ ] **Hello-Agents（主线首选·中文）** · ⏱️ 预计耗时：15–20 小时（主线三选一）
  - 简介：全书 16 章，从 ReAct、Plan-and-Solve、Reflection 手写，到低代码平台、主流多 Agent 框架、自建框架、记忆与 RAG、上下文工程、MCP/A2A、Agentic RL、评测和 DeepResearch 实战。
  - 仓库：[datawhalechina/hello-agents](https://github.com/datawhalechina/hello-agents)

- [ ] **Microsoft AI Agents for Beginners（主线首选·英文）** · ⏱️ 预计耗时：12–15 小时（主线三选一）
  - 简介：微软官方 18 课，系统覆盖 Agent 设计模式、工具调用、Agentic RAG、规划、多 Agent、记忆、MCP、安全和生产化（与 Hello-Agents 二选一精读即可）。
  - 仓库：[microsoft/ai-agents-for-beginners](https://github.com/microsoft/ai-agents-for-beginners)

- [ ] **Hugging Face Agents Course（动手主线）** · ⏱️ 预计耗时：10–12 小时（主线三选一或补充）
  - 简介：HF 官方课程，边学边写，使用 smolagents、LlamaIndex、LangGraph，最后包含一个综合 Capstone 项目。
  - 仓库：[huggingface/agents-course](https://github.com/huggingface/agents-course)

---

## 阶段二：手写原理与底层实现（预计 15–20 小时）

- [ ] **RAG_Techniques（知识库核心）** · ⏱️ 预计耗时：6–8 小时（挑核心示例跑通）
  - 简介：38 个可运行 RAG 技术示例，做知识库类 Agent 前非常值得学一遍。
  - 仓库：[NirDiamant/RAG_Techniques](https://github.com/NirDiamant/RAG_Techniques)

- [ ] **HelloAgents（源码对照）** · ⏱️ 预计耗时：3–4 小时
  - 简介：Hello-Agents 配套框架，适合学完教程后对照阅读框架实现代码。
  - 仓库：[jjyaoao/HelloAgents](https://github.com/jjyaoao/HelloAgents)

- [ ] **How-Agentic（架构进阶）** · ⏱️ 预计耗时：6–8 小时
  - 简介：Datawhale 新项目《从零开始设计智能体》，适合读完 Hello-Agents 后继续深入。
  - 仓库：[datawhalechina/how-agentic](https://github.com/datawhalechina/how-agentic)

- [ ] **learn-claude-code（手写运行时）** · ⏱️ 预计耗时：6–8 小时
  - 简介：从 0 实现一个类似 Claude Code 的 nano agent harness，适合吃透工具循环、上下文压缩和 Agent 运行时。
  - 仓库：[shareAI-lab/learn-claude-code](https://github.com/shareAI-lab/learn-claude-code)

- [ ] **agent-study（36 章全栈实战）** · ⏱️ 预计耗时：15–20 小时（按需选读章节）
  - 简介：36 章全栈实战，从 ReAct 循环到 MCP/A2A、RAG、DSPy、可观测性，全部是可运行 Python 文件。
  - 仓库：[Callous-0923/agent-study](https://github.com/Callous-0923/agent-study)

- [ ] **tiny-universe（底层极客选修）** · ⏱️ 预计耗时：8–12 小时（选修）
  - 简介：手搓 Tiny LLM、Tiny RAG、Tiny Agent，适合喜欢从底层实现的人。
  - 仓库：[datawhalechina/tiny-universe](https://github.com/datawhalechina/tiny-universe)

---

## 阶段三：项目实战与生产化（预计 15–20 小时）

- [ ] **awesome-llm-apps（项目仿写）** · ⏱️ 预计耗时：8–10 小时（挑 2~3 个项目）
  - 简介：100+ Agent、Agent Skills 和 RAG 开源项目，挑 2~3 个亲手跑通并魔改。
  - 仓库：[Shubhamsaboo/awesome-llm-apps](https://github.com/Shubhamsaboo/awesome-llm-apps)

- [ ] **GenAI_Agents（多场景拓展）** · ⏱️ 预计耗时：6–8 小时（挑多 Agent 案例）
  - 简介：50+ Agent 教程和实现，覆盖从单聊机器人到多 Agent 协作系统。
  - 仓库：[NirDiamant/GenAI_Agents](https://github.com/NirDiamant/GenAI_Agents)

- [ ] **agents-towards-production（生产化打磨）** · ⏱️ 预计耗时：6–8 小时
  - 简介：偏生产化的 Agent 教程，覆盖评测、安全限制、可观测性和上线部署。
  - 仓库：[NirDiamant/agents-towards-production](https://github.com/NirDiamant/agents-towards-production)

---

## 阶段四：框架、协议与工程进阶（预计 15–20 小时）

- [ ] **官方 Cookbook（最佳实践）** · ⏱️ 预计耗时：4–6 小时
  - 简介：OpenAI 与 Anthropic 官方的 Agent、工具调用与 RAG 示例。
  - 仓库：[openai/openai-cookbook](https://github.com/openai/openai-cookbook) | [anthropics/claude-cookbooks](https://github.com/anthropics/claude-cookbooks)

- [ ] **OpenAI Agents SDK（轻量多 Agent）** · ⏱️ 预计耗时：4–5 小时
  - 简介：OpenAI 官方轻量多 Agent 框架，支持 handoffs、guardrails、tracing。
  - 仓库：[openai/openai-agents-python](https://github.com/openai/openai-agents-python)

- [ ] **Google ADK + ADK Recipes** · ⏱️ 预计耗时：4–5 小时
  - 简介：Google 官方 Agent 开发套件和实战示例。
  - 仓库：[google/adk-python](https://github.com/google/adk-python)

- [ ] **LangGraph + LangChain Academy** · ⏱️ 预计耗时：8–10 小时
  - 简介：状态图式 Agent 框架与官方配套课程，适合复杂编排场景。
  - 仓库：[langchain-ai/langgraph](https://github.com/langchain-ai/langgraph)

- [ ] **AgentGuide（工程进阶与求职）** · ⏱️ 预计耗时：8–10 小时
  - 简介：偏工程进阶和求职，覆盖 Agent Harness、上下文工程、高级 RAG、MCP、Agentic RL 和 LangGraph。
  - 仓库：[adongwanai/AgentGuide](https://github.com/adongwanai/AgentGuide)

---

## 📅 8 周按周打卡表（每周约 8–10 小时）

> 使用建议：完成每周目标后，将「打卡状态」里的 ⬜ 改为 ✅，并在「产出/笔记」列记录你的代码仓库或复盘链接。

| 周次 | 所属阶段 | 本周核心任务 | 预计投入 | 打卡状态 | 产出 / 笔记链接 |
| :--- | :--- | :--- | :---: | :---: | :--- |
| **第 1 周** | 阶段一：入门 | 浏览 Agent-Learning-Hub | 8–10 h | ⬜ | |
`

// TestParseMarkdownAIAgentRoadmap 验证 Parse Markdown AI Agent Roadmap。
func TestParseMarkdownAIAgentRoadmap(t *testing.T) {
	parsed, err := ParseMarkdown(sampleAIAgentRoadmap, "fallback", "mid")
	if err != nil {
		t.Fatalf("ParseMarkdown failed: %v", err)
	}
	if parsed.Title != "AI Agent 阶段性学习路线清单" {
		t.Fatalf("title = %q", parsed.Title)
	}
	if !strings.Contains(parsed.Description, "核心原则") || !strings.Contains(parsed.Description, "60–80 小时") {
		t.Fatalf("description = %q", parsed.Description)
	}
	if parsed.TotalStages != 4 {
		t.Fatalf("total_stages = %d, want 4", parsed.TotalStages)
	}
	if parsed.TotalNodes != 21 {
		t.Fatalf("total_nodes = %d, want 21", parsed.TotalNodes)
	}
	if len(parsed.ExtraSections) != 1 || !strings.Contains(parsed.ExtraSections[0], "8 周按周打卡表") {
		t.Fatalf("extra_sections = %#v", parsed.ExtraSections)
	}

	wantCounts := []int{7, 6, 3, 5}
	for i, want := range wantCounts {
		if got := len(parsed.Stages[i].Nodes); got != want {
			t.Fatalf("stage %d nodes = %d, want %d", i, got, want)
		}
	}

	// Stage 1: mid of 20-25 = 22.5, without duplicated "预计"
	if parsed.Stages[0].EstimatedHours == nil || *parsed.Stages[0].EstimatedHours != 22.5 {
		t.Fatalf("stage 0 hours = %v, want 22.5", parsed.Stages[0].EstimatedHours)
	}
	if parsed.Stages[0].Description != "预计耗时：20–25 小时" {
		t.Fatalf("stage 0 description = %q", parsed.Stages[0].Description)
	}
	if parsed.Stages[0].Title != "阶段一：零基础补齐与主线入门" {
		t.Fatalf("stage 0 title = %q", parsed.Stages[0].Title)
	}

	// Node checks: difficulty & hours & goal_md
	n0 := parsed.Stages[0].Nodes[0]
	if n0.Title != "Agent-Learning-Hub（建立全局认知）" || n0.Difficulty != "required" {
		t.Fatalf("node 0 = %#v", n0)
	}
	if n0.EstimatedHours == nil || *n0.EstimatedHours != 2 {
		t.Fatalf("node 0 hours = %v, want 2", n0.EstimatedHours)
	}
	if !strings.HasPrefix(n0.GoalMd, "先浏览 Agent 学习路线与资料库") {
		t.Fatalf("node 0 goal_md = %q", n0.GoalMd)
	}

	n1 := parsed.Stages[0].Nodes[1]
	if n1.Difficulty != "advanced" || n1.EstimatedHours == nil || *n1.EstimatedHours != 9 {
		t.Fatalf("node 1 = %#v", n1)
	}
	if !strings.Contains(n1.GoalMd, "8–10 小时（选修）") {
		t.Fatalf("node 1 goal_md missing original range: %q", n1.GoalMd)
	}

	// Stage 2: source_code & project & advanced
	if got := parsed.Stages[1].Nodes[1].Difficulty; got != "source_code" {
		t.Fatalf("HelloAgents difficulty = %q, want source_code", got)
	}
	if got := parsed.Stages[1].Nodes[4].Difficulty; got != "project" {
		t.Fatalf("agent-study difficulty = %q, want project", got)
	}
	if got := parsed.Stages[2].Nodes[0].Difficulty; got != "project" {
		t.Fatalf("awesome-llm-apps difficulty = %q, want project", got)
	}

	// Stage 4: Cookbook dual external links
	cookbook := parsed.Stages[3].Nodes[0]
	if len(cookbook.ExternalResources) != 2 {
		t.Fatalf("cookbook links = %#v, want 2", cookbook.ExternalResources)
	}
	if cookbook.ExternalResources[0].Title != "openai/openai-cookbook" || cookbook.ExternalResources[1].Title != "anthropics/claude-cookbooks" {
		t.Fatalf("cookbook link titles = %#v", cookbook.ExternalResources)
	}
}

// TestParseMarkdownRangeModes 验证 Parse Markdown Range Modes。
func TestParseMarkdownRangeModes(t *testing.T) {
	md := "# Test\n## Stage A（预计 10–14 小时）\n- [ ] Task · 预计耗时：4–6 小时\n"
	minRes, err := ParseMarkdown(md, "", "min")
	if err != nil {
		t.Fatalf("min parse: %v", err)
	}
	if *minRes.Stages[0].EstimatedHours != 10 || *minRes.Stages[0].Nodes[0].EstimatedHours != 4 {
		t.Fatalf("min hours mismatch: stage=%v node=%v", *minRes.Stages[0].EstimatedHours, *minRes.Stages[0].Nodes[0].EstimatedHours)
	}
	maxRes, err := ParseMarkdown(md, "", "max")
	if err != nil {
		t.Fatalf("max parse: %v", err)
	}
	if *maxRes.Stages[0].EstimatedHours != 14 || *maxRes.Stages[0].Nodes[0].EstimatedHours != 6 {
		t.Fatalf("max hours mismatch: stage=%v node=%v", *maxRes.Stages[0].EstimatedHours, *maxRes.Stages[0].Nodes[0].EstimatedHours)
	}
}

// TestParseMarkdownEdgeCasesAndSecurity 验证 Parse Markdown Edge Cases And Security。
func TestParseMarkdownEdgeCasesAndSecurity(t *testing.T) {
	// Empty / no-node inputs
	if _, err := ParseMarkdown("   \n\n  ", "x", "mid"); !errors.Is(err, ErrInvalidMarkdown) {
		t.Fatalf("empty err = %v, want ErrInvalidMarkdown", err)
	}
	if _, err := ParseMarkdown("# Only Heading\n\nParagraph without bullets", "x", "mid"); !errors.Is(err, ErrInvalidMarkdown) {
		t.Fatalf("no-node err = %v, want ErrInvalidMarkdown", err)
	}

	// Unstaged checklist, code fences ignored, checked item mastered, unsafe URLs dropped, duplicates removed
	md := strings.Join([]string{
		"```markdown",
		"## Fake Stage",
		"- [ ] Fake Node",
		"```",
		"- [x] **Done Item**",
		"  - 仓库：[evil](javascript:alert(1)) | [data](data:text/html,hi) | [rel](/local) | [ok](https://example.com/a) | [dup](https://example.com/a)",
		"- [ ] Next Item",
	}, "\n")

	res, err := ParseMarkdown(md, "Fallback Name", "mid")
	if err != nil {
		t.Fatalf("edge parse: %v", err)
	}
	if res.Title != "Fallback Name" {
		t.Fatalf("title = %q, want Fallback Name", res.Title)
	}
	if res.TotalStages != 0 || len(res.UnstagedNodes) != 2 {
		t.Fatalf("stages=%d unstaged=%d", res.TotalStages, len(res.UnstagedNodes))
	}
	first := res.UnstagedNodes[0]
	if first.InitialStatus != "mastered" {
		t.Fatalf("first status = %q, want mastered", first.InitialStatus)
	}
	if len(first.ExternalResources) != 1 || first.ExternalResources[0].URL != "https://example.com/a" {
		t.Fatalf("external resources = %#v", first.ExternalResources)
	}

	// Limits
	tooBig := "# T\n- [ ] A\n" + strings.Repeat("x", MaxImportMarkdownBytes+1)
	if _, err := ParseMarkdown(tooBig, "", "mid"); !errors.Is(err, ErrImportTooLarge) {
		t.Fatalf("size limit err = %v, want ErrImportTooLarge", err)
	}
	var manyStages strings.Builder
	manyStages.WriteString("# Many Stages\n")
	for i := 0; i < maxImportStages+1; i++ {
		fmt.Fprintf(&manyStages, "## S%d\n- [ ] N%d\n", i, i)
	}
	if _, err := ParseMarkdown(manyStages.String(), "", "mid"); !errors.Is(err, ErrImportTooLarge) {
		t.Fatalf("stage limit err = %v, want ErrImportTooLarge", err)
	}
	var manyNodes strings.Builder
	manyNodes.WriteString("# Many Nodes\n## S1\n")
	for i := 0; i < maxImportNodes+1; i++ {
		fmt.Fprintf(&manyNodes, "- [ ] N%d\n", i)
	}
	if _, err := ParseMarkdown(manyNodes.String(), "", "mid"); !errors.Is(err, ErrImportTooLarge) {
		t.Fatalf("node limit err = %v, want ErrImportTooLarge", err)
	}
}

// TestReadImportInputMultipartAndJSON 验证 Read Import Input Multipart And JSON。
func TestReadImportInputMultipartAndJSON(t *testing.T) {
	// Multipart valid .md
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "my-roadmap.md")
	if err != nil {
		t.Fatalf("form file: %v", err)
	}
	_, _ = fw.Write([]byte("- [ ] Step 1\n"))
	_ = mw.WriteField("range_mode", "min")
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/import", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	in, err := readImportInput(req)
	if err != nil {
		t.Fatalf("multipart readImportInput: %v", err)
	}
	if in.FallbackTitle != "my-roadmap" || in.RangeMode != "min" || !strings.Contains(in.ContentMd, "Step 1") {
		t.Fatalf("unexpected input: %#v", in)
	}

	// Multipart unsupported extension
	var badBuf bytes.Buffer
	bw := multipart.NewWriter(&badBuf)
	bfw, _ := bw.CreateFormFile("file", "evil.exe")
	_, _ = bfw.Write([]byte("- [ ] Step 1\n"))
	_ = bw.Close()
	badReq := httptest.NewRequest(http.MethodPost, "/import", &badBuf)
	badReq.Header.Set("Content-Type", bw.FormDataContentType())
	if _, err := readImportInput(badReq); !errors.Is(err, ErrInvalidMarkdown) {
		t.Fatalf("bad ext err = %v, want ErrInvalidMarkdown", err)
	}

	// JSON
	jsonReq := httptest.NewRequest(http.MethodPost, "/import", strings.NewReader(`{"content_md":"- [ ] A","title":"Custom","range_mode":"max"}`))
	jsonReq.Header.Set("Content-Type", "application/json")
	jin, err := readImportInput(jsonReq)
	if err != nil {
		t.Fatalf("json readImportInput: %v", err)
	}
	if jin.FallbackTitle != "Custom" || jin.RangeMode != "max" {
		t.Fatalf("unexpected json input: %#v", jin)
	}
}
