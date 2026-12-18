package httpapi

import "net/http"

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

func (h *handler) getCluster(w http.ResponseWriter, r *http.Request) {
	c, err := h.tasks.Cluster(r.Context())
	if err != nil {
		writeTaskError(w, r, err)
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
				name := c.TaskNames[slot.TaskID]
				slots[j].TaskID, slots[j].TaskName = &slot.TaskID, &name
			}
		}
		view.Nodes[i] = nodeView{node.Name, node.Capacity, node.Free, slots}
	}
	writeJSON(w, http.StatusOK, view)
}
