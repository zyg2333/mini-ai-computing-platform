package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/scheduler"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

func (s *Service) Submit(ctx context.Context, rawName string, gpus int) (domain.Task, error) {
	name, err := normalizeTaskName(rawName)
	if err != nil {
		return domain.Task{}, err
	}
	if gpus < 1 {
		return domain.Task{}, &InvalidRequestError{Field: "requestedGPUs", Reason: "申请 GPU 数至少为 1"}
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var task domain.Task
	var rejection error
	err = s.db.Write(ctx, func(tx *store.Tx) error {
		limit, err := tx.MaxNodeCapacity(ctx)
		if err != nil {
			return err
		}
		if gpus > limit {
			rejection = &LimitExceededError{Limit: limit}
			return rejection
		}
		id, err := s.newID()
		if err != nil {
			return fmt.Errorf("generate task ID: %w", err)
		}
		if !canonicalID(id) {
			return errors.New("generator returned a noncanonical task ID")
		}
		task = domain.Task{
			ID: id, Name: name, RequestedGPUs: gpus,
			SubmittedAt: s.now().UTC(),
		}
		if _, err := task.TransitionTo(domain.Queued); err != nil {
			return err
		}
		if err := tx.InsertTask(ctx, task); err != nil {
			return err
		}
		return s.schedule(ctx, tx, task.SubmittedAt, &task)
	})
	if err != nil {
		// Only expose our own rejection, even if the transaction wraps it.
		if errors.Is(err, rejection) {
			return domain.Task{}, rejection
		}
		return domain.Task{}, &InternalError{cause: err}
	}
	return task, nil
}

// schedule uses the caller's write transaction and timestamp for the whole round.
// On submission it also fills in the new task's state at the end of the round.
func (s *Service) schedule(ctx context.Context, tx *store.Tx, at time.Time, submitted *domain.Task) error {
	nodes, err := tx.NodeOccupancy(ctx)
	if err != nil {
		return err
	}
	queue, err := tx.Queue(ctx)
	if err != nil {
		return err
	}
	result := scheduler.Schedule(nodes, queue, s.policies)
	if submitted != nil {
		submitted.QueueReason = result.Reasons[submitted.ID]
	}
	for _, admission := range result.Admissions {
		admitted := admission.Task
		if _, err := admitted.TransitionTo(domain.Running); err != nil {
			return err
		}
		if err := tx.Admit(ctx, admitted.ID, admission.Placement, at); err != nil {
			return err
		}
		if submitted != nil && admitted.ID == submitted.ID {
			*submitted = admitted
			submitted.AdmittedAt = &at
			submitted.Placement = &admission.Placement
		}
	}
	return nil
}

const taskNameSymbols = "-_."

func normalizeTaskName(raw string) (string, error) {
	const maxRunes = 64
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", invalidTaskName("任务名称不能为空")
	}
	if utf8.RuneCountInString(name) > maxRunes {
		return "", invalidTaskName(fmt.Sprintf("任务名称不能超过 %d 个字符（按 Unicode 码点计算）", maxRunes))
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" "+taskNameSymbols, r) {
			return "", invalidTaskName("任务名称含有不允许的字符")
		}
	}
	return name, nil
}

func invalidTaskName(reason string) error {
	symbols := strings.Join(strings.Split(taskNameSymbols, ""), "、")
	return &InvalidRequestError{
		Field:  "name",
		Reason: reason + "。可使用 Unicode 字母、十进制数字和符号（" + symbols + "），空白字符只允许半角空格（U+0020）",
	}
}
