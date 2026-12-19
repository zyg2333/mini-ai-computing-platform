package bench

import (
	"errors"
	"math"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
)

// RandomTopologies returns the benchmark topologies in report order.
func RandomTopologies() []domain.Topology {
	return []domain.Topology{
		{"node-a": 4, "node-b": 2},
		{"node-a": 8, "node-b": 8, "node-c": 4, "node-d": 2},
	}
}

var randomSeeds = [...]uint64{1, 2, 3, 4, 5}

// RandomSeeds returns the fixed seeds used for each benchmark topology.
func RandomSeeds() []uint64 {
	return slices.Clone(randomSeeds[:])
}

const (
	batchSize        = 200
	largeProbability = 0.3
	meanDuration     = 10
	randomLoadFactor = 0.8
)

// RandomWorkload generates one batch to replay under every policy.
func RandomWorkload(topology domain.Topology, seed uint64) ([]Task, error) {
	total, largest, err := topologyCapacity(topology)
	if err != nil {
		return nil, err
	}
	smallMax := largest / 2
	if smallMax == 0 {
		return nil, errors.New("random workload requires a node with at least 2 GPUs")
	}
	meanSmall := float64(1+smallMax) / 2
	meanGPUs := largeProbability*float64(largest) + (1-largeProbability)*meanSmall
	lambda := randomLoadFactor * float64(total) / (meanGPUs * meanDuration)

	rng := rand.New(rand.NewPCG(seed, 0))
	tasks := make([]Task, batchSize)
	var arrival float64
	for i := range tasks {
		if i > 0 {
			arrival += rng.ExpFloat64() / lambda
		}
		request := largest
		if rng.Float64() >= largeProbability {
			request = 1 + rng.IntN(smallMax)
		}
		duration := rng.ExpFloat64() * meanDuration
		tasks[i] = Task{
			Arrival:       time.Duration(math.Round(arrival * float64(time.Second))),
			RequestedGPUs: request,
			Duration:      max(time.Nanosecond, time.Duration(math.Round(duration*float64(time.Second)))),
		}
	}
	return tasks, nil
}
