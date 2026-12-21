package store_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

func TestRecordJobResultRejectsCancellation(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "platform.db"), store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	at := time.Now().UTC()
	task := domain.Task{ID: "job-result", Name: "demo", RequestedGPUs: 1, Status: domain.Queued, SubmittedAt: at}
	if err := db.Write(ctx, func(tx *store.Tx) error {
		if err := tx.InsertTask(ctx, task); err != nil {
			return err
		}
		task.Status, task.Round, task.AdmittedAt, task.JobUID = domain.Running, 1, &at, "job-A"
		if err := tx.AdmitQuota(ctx, task); err != nil {
			return err
		}
		return tx.RecordJob(ctx, task.ID, task.JobUID, at)
	}); err != nil {
		t.Fatal(err)
	}
	task.Status = domain.Canceled
	if err := db.Write(ctx, func(tx *store.Tx) error {
		return tx.RecordJobResult(ctx, task, at)
	}); err == nil {
		t.Error("accepted CANCELED as a Job result")
	}
	if events, err := db.TaskEvents(ctx, task.ID); err != nil || len(events) != 3 {
		t.Fatalf("unexpected events after invalid Job result: %+v, %v", events, err)
	}
}
