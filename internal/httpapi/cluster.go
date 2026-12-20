package httpapi

import (
	"net/http"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
)

type clusterView struct {
	TotalCapacity int        `json:"totalCapacity"`
	TotalFree     int        `json:"totalFree"`
	MaxNodeFree   int        `json:"maxNodeFree"`
	Nodes         []nodeView `json:"nodes"`
}

type nodeView struct {
	Name     string     `json:"name"`
	Capacity int        `json:"capacity"`
	Free     int        `json:"free"`
	Slots    []slotView `json:"slots"`
}

type slotView struct {
	Index    int     `json:"index"`
	TaskID   *string `json:"taskId"`
	TaskName *string `json:"taskName"`
}

type quotaClusterView struct {
	TotalAllocatable   int                `json:"totalAllocatable"`
	Admitted           int                `json:"admitted"`
	Remaining          int                `json:"remaining"`
	MaxNodeAllocatable int                `json:"maxNodeAllocatable"`
	ObservedAt         time.Time          `json:"observedAt"`
	Nodes              []observedNodeView `json:"nodes"`
}

type observedNodeView struct {
	Name            string `json:"name"`
	Ready           bool   `json:"ready"`
	Eligible        bool   `json:"eligible"`
	AllocatableGPUs int    `json:"allocatableGpus"`
}

func (h *handler) getCluster(w http.ResponseWriter, r *http.Request) {
	if h.opts.Mode == domain.ModeK8s {
		h.getQuotaCluster(w, r)
		return
	}
	c, err := h.tasks.Cluster(r.Context())
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	view := clusterView{
		TotalCapacity: c.TotalCapacity, TotalFree: c.TotalFree, MaxNodeFree: c.MaxNodeFree,
		Nodes: make([]nodeView, len(c.Nodes)),
	}
	for i, node := range c.Nodes {
		slots := make([]slotView, len(node.Slots))
		for j, slot := range node.Slots {
			slots[j].Index = slot.Number
			if slot.TaskID != "" {
				slots[j].TaskID, slots[j].TaskName = &slot.TaskID, &slot.TaskName
			}
		}
		view.Nodes[i] = nodeView{node.Name, node.Capacity, node.Free, slots}
	}
	writeJSON(w, http.StatusOK, view)
}

func (h *handler) getQuotaCluster(w http.ResponseWriter, r *http.Request) {
	c, err := h.tasks.QuotaCluster(r.Context())
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	view := quotaClusterView{
		TotalAllocatable: c.Capacity.TotalAllocatable(), Admitted: c.Admitted, Remaining: c.Remaining(),
		MaxNodeAllocatable: c.Capacity.MaxNodeAllocatable(), ObservedAt: c.Capacity.ObservedAt,
		Nodes: make([]observedNodeView, len(c.Capacity.Nodes)),
	}
	for i, node := range c.Capacity.Nodes {
		view.Nodes[i] = observedNodeView{node.Name, node.Ready, node.Eligible, node.AllocatableGPUs}
	}
	writeJSON(w, http.StatusOK, view)
}
