#!/usr/bin/env bash
# Build the CUDA scenario library used by `go build -tags cuda`.
set -euo pipefail
cd "$(dirname "$0")"
export PATH="/home/edge/.local/bin:$PATH" # gcc-11 symlinks for nvcc
nvcc -O3 -arch=sm_86 -c sim.cu -o sim.o
ar rcs libgpusim.a sim.o
echo "built $(pwd)/libgpusim.a"
