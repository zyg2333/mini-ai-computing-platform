package scheduler

import "github.com/zyg2333/mini-ai-computing-platform/internal/domain"

type QuotaResult struct {
	Admissions []domain.Task
	Reasons    map[string]*domain.QueueReason
}

// ScheduleQuota shares the online queue order with slot scheduling. Each
// admission reduces only the remaining total. Kubernetes chooses the node.
func ScheduleQuota(q domain.Quota, queue []domain.Task, policy domain.QueuePolicy) QuotaResult {
	var result QuotaResult
	waiting := visitQueue(queue, policy, func(n int64) bool { return q.Fits(n) }, func(task domain.Task) {
		q.Admitted += int(task.RequestedGPUs) // Fits bounds it by the remaining quota.
		result.Admissions = append(result.Admissions, task)
	})
	result.Reasons = QuotaReasons(q, waiting, policy)
	return result
}

func QuotaReasons(q domain.Quota, tasks []domain.Task, policy domain.QueuePolicy) map[string]*domain.QueueReason {
	reasons := make(map[string]*domain.QueueReason)
	for _, task := range tasks {
		if task.Status != domain.Queued {
			continue
		}
		kind := domain.InsufficientTotal
		if q.Fits(task.RequestedGPUs) {
			if policy != domain.StrictFIFO {
				continue // A fitting task cannot remain queued under runnable-first.
			}
			kind = domain.BlockedByHead
		}
		reasons[task.ID] = &domain.QueueReason{
			Kind: kind, TotalFree: q.Remaining(), MaxNodeAllocatable: new(q.MaxNodeAllocatable),
		}
	}
	return reasons
}
