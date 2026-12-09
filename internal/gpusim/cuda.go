//go:build cuda

package gpusim

/*
#cgo CFLAGS: -I${SRCDIR}
#cgo LDFLAGS: -L${SRCDIR} -lgpusim -lcudart -lstdc++
#include <stdlib.h>
#include "sim.h"
*/
import "C"

import (
	"fmt"
	"unsafe"
)

// Run evaluates all scenarios on the GPU. Levels are packed contiguously
// per side and every scenario becomes one thread.
func Run(scenarios []Scenario) ([]Result, error) {
	n := len(scenarios)
	if n == 0 {
		return nil, nil
	}
	qty := make([]int64, n)
	buy := make([]C.int, n)
	bidOff := make([]C.int, n)
	bidCnt := make([]C.int, n)
	askOff := make([]C.int, n)
	askCnt := make([]C.int, n)
	var bidPx, bidSz, askPx, askSz []int64
	for i, s := range scenarios {
		qty[i] = s.Qty
		if s.Buy {
			buy[i] = 1
		}
		bidOff[i] = C.int(len(bidPx))
		bidCnt[i] = C.int(len(s.Bids))
		for _, l := range s.Bids {
			bidPx = append(bidPx, l.PriceTicks)
			bidSz = append(bidSz, l.Size)
		}
		askOff[i] = C.int(len(askPx))
		askCnt[i] = C.int(len(s.Asks))
		for _, l := range s.Asks {
			askPx = append(askPx, l.PriceTicks)
			askSz = append(askSz, l.Size)
		}
	}
	outF := make([]int64, n)
	outV := make([]int64, n)
	rc := C.sim_run(
		(*C.longlong)(unsafe.Pointer(&qty[0])),
		(*C.int)(unsafe.Pointer(&buy[0])),
		(*C.int)(unsafe.Pointer(&bidOff[0])),
		(*C.int)(unsafe.Pointer(&bidCnt[0])),
		i64ptr(bidPx), i64ptr(bidSz),
		(*C.int)(unsafe.Pointer(&askOff[0])),
		(*C.int)(unsafe.Pointer(&askCnt[0])),
		i64ptr(askPx), i64ptr(askSz),
		C.int(n),
		(*C.longlong)(unsafe.Pointer(&outF[0])),
		(*C.longlong)(unsafe.Pointer(&outV[0])),
	)
	if rc != 0 {
		return nil, fmt.Errorf("gpusim: CUDA error %d", int(rc))
	}
	out := make([]Result, n)
	for i := range out {
		out[i] = Result{FilledQty: outF[i], FillValueTicks: outV[i]}
	}
	return out, nil
}

func i64ptr(v []int64) *C.longlong {
	if len(v) == 0 {
		return nil
	}
	return (*C.longlong)(unsafe.Pointer(&v[0]))
}
