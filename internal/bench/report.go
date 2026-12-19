package bench

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
)

var queueNames = map[domain.QueuePolicy]string{
	domain.StrictFIFO: "严格先来", domain.RunnableFirst: "可运行优先", domain.NodeProtection: "节点保护",
}

var placementNames = map[domain.PlacementPolicy]string{
	domain.BestFit: "Best Fit", domain.FirstFit: "First Fit",
}

const randomThreshold = 20 * time.Second

// Report replays the benchmark and returns its Markdown report.
func Report() (string, error) {
	var out strings.Builder
	out.WriteString("# 离线调度基准\n\n")
	topologies := RandomTopologies()
	out.WriteString("- 运行 `make bench-sched`，时间单位为秒。\n")
	fmt.Fprintf(&out, "- 人工算例使用 `%s`，节点保护阈值 T=0。\n", topologyName(topologies[0]))
	for _, topology := range topologies {
		fmt.Fprintf(&out, "- 随机实验拓扑 `%s`\n", topologyName(topology))
	}
	fmt.Fprintf(&out, "- 每种拓扑使用种子 `%v`，每批 %d 项任务，所有策略共用同一批负载。随机实验的节点保护阈值 T=%g。\n",
		RandomSeeds(), batchSize, randomThreshold.Seconds())
	fmt.Fprintf(&out, "- Cmax 为最大节点容量。大任务概率 %.0f%%，申请 Cmax 个 GPU。小任务概率 %.0f%%，在 1 到 ⌊Cmax / 2⌋ 之间均匀抽取整数。\n",
		largeProbability*100, (1-largeProbability)*100)
	fmt.Fprintf(&out, "- 时长服从均值为 %d 的指数分布。首项在 t=0 到达，后续到达间隔服从均值为 1/λ 的指数分布。负载强度 ρ=%g，λ = ρ × GPU 总数 ÷（平均申请量 × 平均时长）。\n\n", meanDuration, load)
	out.WriteString("主表各格为 5 个种子的平均值 [最小, 最大]。三项指标均越小越好。只有 5 个种子的未舍入值都严格更小才判为更优，平局或方向不同时记为无一致差异。这一判定不代表统计显著性。\n\n")
	if err := writeHandCases(&out); err != nil {
		return "", err
	}
	for _, topology := range topologies {
		fmt.Fprintf(&out, "\n## `%s`\n", topologyName(topology))
		if err := writeRandomGroups(&out, topology); err != nil {
			return "", fmt.Errorf("%s: %w", topologyName(topology), err)
		}
	}
	return out.String(), nil
}

func topologyName(topology domain.Topology) string {
	var nodes []string
	for _, name := range slices.Sorted(maps.Keys(topology)) {
		nodes = append(nodes, fmt.Sprintf("%s:%d", name, topology[name]))
	}
	return strings.Join(nodes, ",")
}

//go:embed testdata/hand_cases.json
var handCasesJSON []byte

func writeHandCases(out *strings.Builder) error {
	// Decode only inputs. The hand-calculated timelines and metrics stay in tests.
	var cases []struct {
		Name     string
		Workload []Task
		Runs     []struct{ Policies domain.SchedulingPolicies }
	}
	if err := json.Unmarshal(handCasesJSON, &cases); err != nil {
		return err
	}
	out.WriteString("## 人工算例\n\n| 算例 | 队列规则 | 放置规则 | 平均等待 | 最大等待 | 全部完成用时 |\n|---|---|---|---:|---:|---:|\n")
	for _, c := range cases {
		switch c.Name {
		case "M5-d2", "M5-d6", "3a-fragmentation", "3b-preserve-large-node":
		default:
			continue
		}
		for i := range c.Workload {
			c.Workload[i].Arrival *= time.Second
			c.Workload[i].Duration *= time.Second
		}
		for _, run := range c.Runs {
			p := run.Policies
			p.ProtectionThreshold *= time.Second
			result, err := Run(RandomTopologies()[0], p, c.Workload)
			if err != nil {
				return fmt.Errorf("%s %v: %w", c.Name, p, err)
			}
			m := result.Metrics
			fmt.Fprintf(out, "| %s | %s | %s | %.3f | %.3f | %.3f |\n", c.Name,
				queueNames[p.Queue], placementNames[p.Placement], m.MeanWait, m.MaxWait, m.Makespan)
		}
	}
	return nil
}

func writeRandomGroups(out *strings.Builder, topology domain.Topology) error {
	_, largest, err := topologyCapacity(topology)
	if err != nil {
		return err
	}
	queues := []domain.QueuePolicy{domain.StrictFIFO, domain.RunnableFirst, domain.NodeProtection}
	queueGroup := make([]PolicySeries, len(queues))
	best := PolicySeries{Name: placementNames[domain.BestFit]}
	first := PolicySeries{Name: placementNames[domain.FirstFit]}
	var large strings.Builder
	fmt.Fprintf(&large, "\n#### 大任务（申请 %d 个 GPU）\n\n", largest)
	large.WriteString("| 种子 | 策略 | 大任务数量 | 平均等待 | 最大等待 |\n|---:|---|---:|---:|---:|\n")
	for i, seed := range RandomSeeds() {
		workload, err := RandomWorkload(topology, seed)
		if err != nil {
			return fmt.Errorf("seed %d: %w", seed, err)
		}
		for j, queue := range queues {
			p := domain.SchedulingPolicies{Queue: queue, Placement: domain.BestFit}
			if queue == domain.NodeProtection {
				p.ProtectionThreshold = randomThreshold
			}
			result, err := Run(topology, p, workload)
			if err != nil {
				return fmt.Errorf("seed %d %v: %w", seed, p, err)
			}
			queueGroup[j].Name = queueNames[queue]
			queueGroup[j].BySeed[i] = result.Metrics
			if queue == domain.RunnableFirst {
				best.BySeed[i] = result.Metrics
			}
			count, meanWait, maxWait := largeTaskWaits(largest, workload, result.Tasks)
			fmt.Fprintf(&large, "| %d | %s | %d | %.3f | %.3f |\n", seed, queueNames[queue], count, meanWait, maxWait)
		}
		p := domain.SchedulingPolicies{Queue: domain.RunnableFirst, Placement: domain.FirstFit}
		result, err := Run(topology, p, workload)
		if err != nil {
			return fmt.Errorf("seed %d %v: %w", seed, p, err)
		}
		first.BySeed[i] = result.Metrics
	}
	out.WriteString("\n### 队列组（Best Fit）\n\n")
	out.WriteString(GroupReport(queueGroup))
	out.WriteString(large.String())
	out.WriteString("\n### 放置组（可运行优先）\n\n")
	out.WriteString(GroupReport([]PolicySeries{best, first}))
	return nil
}

func largeTaskWaits(largest int, workload []Task, results []TaskResult) (count int, meanWait, maxWait float64) {
	var total, longest time.Duration
	for i, task := range workload {
		if task.RequestedGPUs == largest {
			wait := results[i].AdmittedAt - task.Arrival
			count++
			total += wait
			longest = max(longest, wait)
		}
	}
	if count == 0 {
		return 0, 0, 0
	}
	return count, total.Seconds() / float64(count), longest.Seconds()
}

// PolicySeries holds one policy's metrics in RandomSeeds order.
type PolicySeries struct {
	Name   string
	BySeed [len(randomSeeds)]Metrics
}

var columns = []struct {
	name  string
	value func(Metrics) float64
}{
	{"平均等待", func(m Metrics) float64 { return m.MeanWait }},
	{"最大等待", func(m Metrics) float64 { return m.MaxWait }},
	{"全部完成用时", func(m Metrics) float64 { return m.Makespan }},
}

// GroupReport compares policies replayed on the same five workloads.
func GroupReport(series []PolicySeries) string {
	var out strings.Builder
	out.WriteString("| 策略 | 平均等待 | 最大等待 | 全部完成用时 |\n|---|---:|---:|---:|\n")
	for _, policy := range series {
		fmt.Fprintf(&out, "| %s |", policy.Name)
		for _, column := range columns {
			low, high := column.value(policy.BySeed[0]), column.value(policy.BySeed[0])
			var total float64
			for _, metrics := range policy.BySeed {
				x := column.value(metrics)
				total += x
				low, high = min(low, x), max(high, x)
			}
			fmt.Fprintf(&out, " %.3f [%.3f, %.3f] |", total/float64(len(policy.BySeed)), low, high)
		}
		out.WriteByte('\n')
	}

	out.WriteString("\n#### 一致性判定\n\n| 策略对 | 平均等待 | 最大等待 | 全部完成用时 |\n|---|---|---|---|\n")
	for i, a := range series {
		for _, b := range series[i+1:] {
			fmt.Fprintf(&out, "| %s vs %s |", a.Name, b.Name)
			for _, column := range columns {
				fmt.Fprintf(&out, " %s |", verdict(a, b, column.value))
			}
			out.WriteByte('\n')
		}
	}
	out.WriteString("\n#### 逐种子明细\n\n| 种子 | 策略 | 平均等待 | 最大等待 | 全部完成用时 |\n|---:|---|---:|---:|---:|\n")
	for i, seed := range RandomSeeds() {
		for _, policy := range series {
			m := policy.BySeed[i]
			fmt.Fprintf(&out, "| %d | %s | %.3f | %.3f | %.3f |\n", seed, policy.Name, m.MeanWait, m.MaxWait, m.Makespan)
		}
	}
	return out.String()
}

func verdict(a, b PolicySeries, value func(Metrics) float64) string {
	aWins, bWins := true, true
	for i := range a.BySeed {
		x, y := value(a.BySeed[i]), value(b.BySeed[i])
		aWins = aWins && x < y
		bWins = bWins && y < x
	}
	if aWins {
		return a.Name + " 5 个种子均更优"
	}
	if bWins {
		return b.Name + " 5 个种子均更优"
	}
	return "无一致差异"
}
