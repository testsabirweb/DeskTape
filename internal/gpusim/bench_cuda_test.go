//go:build cuda

package gpusim

import (
	"fmt"
	"testing"
)

func benchScenarios(n int) []Scenario {
	sc := make([]Scenario, n)
	for i := range sc {
		sc[i] = Scenario{
			Buy:  i%3 != 0,
			Qty:  int64(i%20 + 1),
			Bids: []Level{{100, 5}, {99, 7}, {98, 9}},
			Asks: []Level{{101, 4}, {102, 6}, {103, 8}},
		}
	}
	return sc
}

func BenchmarkScenarioBatch(b *testing.B) {
	for _, n := range []int{1000, 10000, 100000} {
		sc := benchScenarios(n)
		b.Run(fmt.Sprintf("cpu/%d", n), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				RunCPU(sc)
			}
			b.ReportMetric(float64(n)*float64(b.N)/b.Elapsed().Seconds(), "scenarios/s")
		})
		b.Run(fmt.Sprintf("gpu/%d", n), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := Run(sc); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(n)*float64(b.N)/b.Elapsed().Seconds(), "scenarios/s")
		})
	}
}
