package bench_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/bench"
	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
)

func TestGroupReport(t *testing.T) {
	// The first mean waits look equal at three decimals. Max waits tie
	// on the last seed, and makespans change direction on the fourth.
	got := bench.GroupReport([]bench.PolicySeries{
		{Name: "甲", BySeed: [5]bench.Metrics{
			{MeanWait: 3, MaxWait: 8, Makespan: 11},
			{MeanWait: 1, MaxWait: 6, Makespan: 12},
			{MeanWait: 6, MaxWait: 9, Makespan: 13},
			{MeanWait: 2, MaxWait: 7, Makespan: 16},
			{MeanWait: 4, MaxWait: 10, Makespan: 15},
		}},
		{Name: "乙", BySeed: [5]bench.Metrics{
			{MeanWait: 3.0001, MaxWait: 9, Makespan: 12},
			{MeanWait: 2, MaxWait: 7, Makespan: 13},
			{MeanWait: 7, MaxWait: 10, Makespan: 14},
			{MeanWait: 3, MaxWait: 8, Makespan: 15},
			{MeanWait: 5, MaxWait: 10, Makespan: 16},
		}},
		{Name: "丙", BySeed: [5]bench.Metrics{
			{MeanWait: 0, MaxWait: 1, Makespan: 10},
			{MeanWait: 0, MaxWait: 1, Makespan: 10},
			{MeanWait: 0, MaxWait: 1, Makespan: 10},
			{MeanWait: 0, MaxWait: 1, Makespan: 10},
			{MeanWait: 0, MaxWait: 1, Makespan: 10},
		}},
	})
	for _, row := range []string{
		"| 甲 | 3.200 [1.000, 6.000] | 8.000 [6.000, 10.000] | 13.400 [11.000, 16.000] |",
		"| 甲 vs 乙 | 甲 5 个种子均更优 | 无一致差异 | 无一致差异 |",
		"| 甲 vs 丙 | 丙 5 个种子均更优 | 丙 5 个种子均更优 | 丙 5 个种子均更优 |",
		"| 乙 vs 丙 | 丙 5 个种子均更优 | 丙 5 个种子均更优 | 丙 5 个种子均更优 |",
	} {
		if !strings.Contains(got, row) {
			t.Errorf("missing %q in report:\n%s", row, got)
		}
	}
}

func TestReportParameters(t *testing.T) {
	report, err := bench.Report()
	if err != nil {
		t.Fatal(err)
	}
	header, _, ok := strings.Cut(report, "\n## ")
	if !ok {
		t.Fatal("missing report sections")
	}
	for _, parameter := range []string{
		"make bench-sched", "人工算例使用 `node-a:4,node-b:2`，节点保护阈值 T=0。",
		"随机实验拓扑 `node-a:4,node-b:2`", "随机实验拓扑 `node-a:8,node-b:8,node-c:4,node-d:2`",
		"[1 2 3 4 5]", "每批 200 项", "随机实验的节点保护阈值 T=20。",
		"大任务概率 30%", "小任务概率 70%", "1 到 ⌊Cmax / 2⌋",
		"均值为 10 的指数分布", "t=0", "均值为 1/λ 的指数分布", "ρ=0.8，",
	} {
		if !strings.Contains(header, parameter) {
			t.Errorf("missing %q in report header", parameter)
		}
	}
}

func TestReportHandCases(t *testing.T) {
	got, err := bench.Report()
	if err != nil {
		t.Fatal(err)
	}
	_, tail, ok := strings.Cut(got, "## 人工算例\n")
	if !ok {
		t.Fatal("missing hand cases")
	}
	table, _, _ := strings.Cut(tail, "\n## ")
	if rows := strings.Count(table, "\n|") - 2; rows != 10 {
		t.Fatalf("got %d hand case rows, want 10:\n%s", rows, table)
	}
	cases := handCases(t)
	queue := map[domain.QueuePolicy]string{
		domain.StrictFIFO: "严格先来", domain.RunnableFirst: "可运行优先", domain.NodeProtection: "节点保护",
	}
	placement := map[domain.PlacementPolicy]string{domain.BestFit: "Best Fit", domain.FirstFit: "First Fit"}
	for name, want := range map[string]int{
		"M5-d2": 3, "M5-d6": 3, "3a-fragmentation": 2, "3b-preserve-large-node": 2,
	} {
		i := slices.IndexFunc(cases, func(c handCase) bool { return c.Name == name })
		if i < 0 || len(cases[i].Runs) != want {
			t.Fatalf("expected %d hand calculations for %s", want, name)
		}
		if got := strings.Count(table, "| "+name+" |"); got != want {
			t.Errorf("%s: got %d rows, want %d", name, got, want)
		}
		for _, run := range cases[i].Runs {
			m := run.Metrics
			row := fmt.Sprintf("| %s | %s | %s | %.3f | %.3f | %.3f |", name,
				queue[run.Policies.Queue], placement[run.Policies.Placement], m.MeanWait, m.MaxWait, m.Makespan)
			if !strings.Contains(table, row) {
				t.Errorf("missing hand result for %s %v in:\n%s", name, run.Policies, table)
			}
		}
	}
}

func TestReportLargeTasks(t *testing.T) {
	report, err := bench.Report()
	if err != nil {
		t.Fatal(err)
	}
	// Cross-checked from tasks occupying Cmax slots, using completion minus
	// duration minus arrival. Both tables include a max below the all-task max.
	for _, tc := range []struct {
		heading string
		row     string
	}{
		{"#### 大任务（申请 4 个 GPU）", "| 3 | 节点保护 | 47 | 64.037 | 109.879 |"},
		{"#### 大任务（申请 4 个 GPU）", "| 2 | 可运行优先 | 70 | 96.942 | 181.627 |"},
		{"#### 大任务（申请 8 个 GPU）", "| 2 | 严格先来 | 70 | 67.981 | 113.066 |"},
	} {
		_, rest, ok := strings.Cut(report, tc.heading)
		if !ok {
			t.Fatalf("missing %s", tc.heading)
		}
		table, _, _ := strings.Cut(rest, "\n### ")
		if !strings.Contains(table, tc.row) {
			t.Errorf("%s: missing %q", tc.heading, tc.row)
		}
	}
}

func TestReportDeterministic(t *testing.T) {
	first, err := bench.Report()
	if err != nil {
		t.Fatal(err)
	}
	second, err := bench.Report()
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("two full reports differ")
	}
	for marker, want := range map[string]int{
		"make bench-sched":                         1,
		"## `node-a:4,node-b:2`":                   1,
		"## `node-a:8,node-b:8,node-c:4,node-d:2`": 1,
		"### 队列组（Best Fit）":                        2,
		"### 放置组（可运行优先）":                           2,
		"#### 一致性判定":                               4,
		"#### 逐种子明细":                               4,
		"#### 大任务":                                 2,
		"| 5 | 节点保护 |":                             4, // Each topology has a detail row and a large-task row.
		"| 5 | First Fit |":                        2,
	} {
		if got := strings.Count(first, marker); got != want {
			t.Errorf("%q occurs %d times, want %d", marker, got, want)
		}
	}
}
