// 本文件测试RAG 检索评测指标。
package eval

import (
	"testing"

	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/rag/retriever"
)

// TestEvaluateCaseAndAggregateSummary 验证 Evaluate Case And Aggregate Summary。
func TestEvaluateCaseAndAggregateSummary(t *testing.T) {
	docA := uuid.New()
	docB := uuid.New()

	c1 := EvalCase{ID: uuid.New(), Question: "redis timeout", ExpectedDocIDs: []uuid.UUID{docA}}
	hits1 := []retriever.ChunkHit{
		{DocumentID: docB, Title: "Other"},
		{DocumentID: docA, Title: "Redis Runbook"},
	}
	r1 := EvaluateCase(c1, hits1, "hybrid", 5)
	if !r1.Passed || r1.MatchedRank != 2 || r1.ReciprocalRank != 0.5 {
		t.Fatalf("r1 = %+v", r1)
	}

	c2 := EvalCase{ID: uuid.New(), Question: "oom", ExpectedKeywords: []string{"cgroup", "memory"}}
	hits2 := []retriever.ChunkHit{
		{DocumentID: docB, Title: "OOM Guide", Content: "check cgroup memory limit"},
	}
	r2 := EvaluateCase(c2, hits2, "hybrid", 5)
	if !r2.Passed || r2.MatchedRank != 1 {
		t.Fatalf("r2 = %+v", r2)
	}

	c3 := EvalCase{ID: uuid.New(), Question: "quantum toaster", ExpectNoAnswer: true}
	r3 := EvaluateCase(c3, nil, "hybrid", 5)
	if !r3.Passed || !r3.IsNoAnswer {
		t.Fatalf("r3 = %+v", r3)
	}

	sum := AggregateSummary("hybrid", 5, []CaseRunResult{r1, r2, r3})
	if sum.TotalCases != 3 || sum.PassedCases != 3 || sum.HitAtK != 1.0 || sum.NoAnswerAccuracy != 1.0 {
		t.Fatalf("sum = %+v", sum)
	}
	if sum.MRR != 0.75 {
		t.Fatalf("MRR = %v, want 0.75", sum.MRR)
	}
}
