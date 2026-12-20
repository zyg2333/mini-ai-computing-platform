package httpapi

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
)

func parseTaskQuery(raw string) (domain.TaskQuery, *apiError) {
	q := domain.TaskQuery{Page: 1, PageSize: 20, Sort: domain.SortSubmitted}
	seen := make(map[string]bool)
	// URL.Query silently drops malformed values. Keep the key for details.field.
	for pair := range strings.SplitSeq(raw, "&") {
		if pair == "" {
			continue
		}
		key, value, _ := strings.Cut(pair, "=")
		field, err := url.QueryUnescape(key)
		if err != nil {
			return invalidQuery(key, "查询参数名编码不合法")
		}
		value, err = url.QueryUnescape(value)
		if err != nil {
			return invalidQuery(field, "查询参数值编码不合法")
		}
		if seen[field] && field != "status" {
			return invalidQuery(field, "查询参数不能重复")
		}
		seen[field] = true
		switch field {
		case "page":
			q.Page, err = strconv.ParseInt(value, 10, 64)
			if err != nil || q.Page < 1 {
				return invalidQuery(field, "页码必须是正整数")
			}
		case "pageSize":
			q.PageSize, err = strconv.Atoi(value)
			if err != nil || q.PageSize < 1 || q.PageSize > 100 {
				return invalidQuery(field, "每页任务数必须是 1 到 100 的整数")
			}
		case "sort":
			q.Sort = domain.TaskSort(value)
			switch q.Sort {
			case domain.SortSubmitted, domain.SortRequestedGPUs, domain.SortWaitSeconds:
			default:
				return invalidQuery(field, "排序字段必须是 submitted、requestedGpus 或 waitSeconds")
			}
		case "order":
			if value != "asc" && value != "desc" {
				return invalidQuery(field, "排序方向必须是 asc 或 desc")
			}
			q.Ascending = value == "asc"
		case "status":
			status := domain.TaskStatus(value)
			switch status {
			case domain.Queued, domain.Running, domain.Completed, domain.Canceled, domain.Canceling, domain.Failed:
				if !slices.Contains(q.Statuses, status) {
					q.Statuses = append(q.Statuses, status)
				}
			default:
				return invalidQuery(field, "任务状态无效")
			}
		default:
			return invalidQuery(field, "未定义的查询参数")
		}
	}
	return q, nil
}

func invalidQuery(field, reason string) (domain.TaskQuery, *apiError) {
	err := invalidArgument(&field, reason)
	return domain.TaskQuery{}, &err
}
