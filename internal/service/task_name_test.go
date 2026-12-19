package service_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
)

func TestSubmitTaskName(t *testing.T) {
	maxName := strings.Repeat("训", 64)
	for _, tc := range []struct {
		name, input, want string
	}{
		{"surrounding whitespace", "  train-v1 \n", "train-v1"},
		{"surrounding NBSP", "\u00a0train\u00a0", "train"},
		{"internal spaces", "\u3000训练  任务\t", "训练  任务"},
		{"64 code points after trimming", " " + maxName + "\n", maxName},
		{"mixed scripts", "训练任务 v1", "训练任务 v1"},
		{"underscore and period", "ResNet50_lr0.1", "ResNet50_lr0.1"},
		{"Unicode letters and decimal digits", "αé٣", "αé٣"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := startTasks(t, "", servicetest.WithTaskIDs())
			task := submit(t, svc, tc.input, 1)
			saved := getTask(t, svc, task.ID)
			if task.Name != tc.want || saved.Name != tc.want {
				t.Errorf("returned %q and saved %q, want %q", task.Name, saved.Name, tc.want)
			}
			history := events(t, svc, task.ID)
			if len(history) == 0 || history[0].Kind != domain.Submitted || history[0].Details.Name != tc.want {
				t.Errorf("events = %+v, want submission with name %q", history, tc.want)
			}
		})
	}
}

func TestDuplicateTaskNames(t *testing.T) {
	svc := startTasks(t, "", servicetest.WithTaskIDs())
	first := submit(t, svc, " train ", 4)
	// Cleanup only checks the state after the second submission.
	servicetest.CheckInvariants(t, svc, domain.RunnableFirst)
	second := submit(t, svc, " train ", 4)
	if first.ID == second.ID || first.Name != "train" || second.Name != "train" {
		t.Errorf("expected distinct tasks named train, got %+v and %+v", first, second)
	}
	if tasks := listTasks(t, svc); len(tasks) != 2 || tasks[0].ID != first.ID || tasks[1].ID != second.ID {
		t.Errorf("expected both tasks in submission order, got %+v", tasks)
	}
}

func TestRejectInvalidTaskName(t *testing.T) {
	const disallowed = "含有不允许的字符"
	for _, tc := range []struct {
		name, input, reason string
	}{
		{"empty", "", "不能为空"},
		{"only whitespace", " \t\u00a0\u3000\n", "不能为空"},
		{"65 code points", strings.Repeat("训", 65), "超过 64"},
		{"length before characters", "/" + strings.Repeat("a", 64), "超过 64"},
		{"tab", "train\tv1", disallowed},
		{"newline", "train\nv1", disallowed},
		{"zero-width space", "a\u200bb", disallowed},
		{"full-width space", "训练\u3000任务", disallowed},
		{"NBSP", "tr\u00a0ain", disallowed},
		{"punctuation", "模型/实验#3", disallowed},
		{"slash", "模型/实验", disallowed},
		{"hash", "实验#3", disallowed},
		{"emoji", "👍", disallowed},
		{"combining mark", "e\u0301", disallowed},
		{"non-decimal number", "x²", disallowed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := startTasks(t, "", servicetest.WithTaskIDs())
			submit(t, svc, "A", 2)
			before := servicetest.ReadSnapshot(t, svc)
			_, err := svc.Submit(t.Context(), tc.input, 1)
			requireUnchanged(t, svc, before)
			invalid, ok := errors.AsType[*service.InvalidRequestError](err)
			if !ok || invalid.Field != "name" || !strings.Contains(invalid.Reason, tc.reason) {
				t.Fatalf("got %v, want invalid name with reason containing %q", err, tc.reason)
			}
			for _, hint := range []string{"请求不合法", "字母", "十进制数字", "符号（-、_、.）", "只允许半角空格"} {
				if !strings.Contains(err.Error(), hint) {
					t.Errorf("message %q missing %q", err, hint)
				}
			}
		})
	}
}
