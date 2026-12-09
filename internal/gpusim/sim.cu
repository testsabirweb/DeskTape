#include <cuda_runtime.h>
#include "sim.h"

__global__ void sim_kernel(const long long *qty, const int *buy,
                           const int *bidOff, const int *bidCnt,
                           const long long *bidPx, const long long *bidSz,
                           const int *askOff, const int *askCnt,
                           const long long *askPx, const long long *askSz,
                           int n, long long *outFilled, long long *outValue) {
  int i = blockIdx.x * blockDim.x + threadIdx.x;
  if (i >= n) return;
  long long remaining = qty[i];
  const int off = buy[i] ? askOff[i] : bidOff[i];
  const int cnt = buy[i] ? askCnt[i] : bidCnt[i];
  const long long *px = buy[i] ? askPx : bidPx;
  const long long *sz = buy[i] ? askSz : bidSz;
  long long filled = 0, value = 0;
  for (int k = 0; k < cnt && remaining > 0; ++k) {
    long long take = sz[off + k];
    if (take > remaining) take = remaining;
    filled += take;
    value += take * px[off + k];
    remaining -= take;
  }
  outFilled[i] = filled;
  outValue[i] = value;
}

/* One cached device block, grown as needed and reused across calls. All
 * long long arrays come first so every pointer stays 8-byte aligned. */
static void *gBlock = 0;
static size_t gCap = 0;

extern "C" int sim_run(const long long *qty, const int *buy,
                       const int *bidOff, const int *bidCnt,
                       const long long *bidPx, const long long *bidSz,
                       const int *askOff, const int *askCnt,
                       const long long *askPx, const long long *askSz,
                       int n, long long *outFilled, long long *outValue) {
  if (n <= 0) return 0;
  const size_t nb = (size_t)n * sizeof(int);
  const size_t nq = (size_t)n * sizeof(long long);
  const int bidTotal = bidOff[n - 1] + bidCnt[n - 1];
  const int askTotal = askOff[n - 1] + askCnt[n - 1];
  const size_t levels = (size_t)(bidTotal + askTotal);
  const size_t total = 3 * nq + 2 * levels * sizeof(long long) + 6 * nb;

  cudaError_t err = cudaSuccess;
  if (total > gCap) {
    if (gBlock) cudaFree(gBlock);
    gBlock = 0;
    gCap = 0;
    err = cudaMalloc(&gBlock, total);
    if (err) return -(int)err;
    gCap = total;
  }

  char *p = (char *)gBlock;
  long long *dQty = (long long *)p; p += nq;
  long long *dBF = (long long *)p; p += nq;
  long long *dVal = (long long *)p; p += nq;
  long long *dBidPx = (long long *)p; p += (size_t)bidTotal * sizeof(long long);
  long long *dBidSz = (long long *)p; p += (size_t)bidTotal * sizeof(long long);
  long long *dAskPx = (long long *)p; p += (size_t)askTotal * sizeof(long long);
  long long *dAskSz = (long long *)p; p += (size_t)askTotal * sizeof(long long);
  int *dBuy = (int *)p; p += nb;
  int *dBidOff = (int *)p; p += nb;
  int *dBidCnt = (int *)p; p += nb;
  int *dAskOff = (int *)p; p += nb;
  int *dAskCnt = (int *)p; p += nb;

  if ((err = cudaMemcpy(dQty, qty, nq, cudaMemcpyHostToDevice))) return -(int)err;
  if ((err = cudaMemcpy(dBuy, buy, nb, cudaMemcpyHostToDevice))) return -(int)err;
  if ((err = cudaMemcpy(dBidOff, bidOff, nb, cudaMemcpyHostToDevice))) return -(int)err;
  if ((err = cudaMemcpy(dBidCnt, bidCnt, nb, cudaMemcpyHostToDevice))) return -(int)err;
  if ((err = cudaMemcpy(dAskOff, askOff, nb, cudaMemcpyHostToDevice))) return -(int)err;
  if ((err = cudaMemcpy(dAskCnt, askCnt, nb, cudaMemcpyHostToDevice))) return -(int)err;
  if (bidTotal > 0) {
    if ((err = cudaMemcpy(dBidPx, bidPx, (size_t)bidTotal * sizeof(long long), cudaMemcpyHostToDevice))) return -(int)err;
    if ((err = cudaMemcpy(dBidSz, bidSz, (size_t)bidTotal * sizeof(long long), cudaMemcpyHostToDevice))) return -(int)err;
  }
  if (askTotal > 0) {
    if ((err = cudaMemcpy(dAskPx, askPx, (size_t)askTotal * sizeof(long long), cudaMemcpyHostToDevice))) return -(int)err;
    if ((err = cudaMemcpy(dAskSz, askSz, (size_t)askTotal * sizeof(long long), cudaMemcpyHostToDevice))) return -(int)err;
  }

  int block = 256;
  int grid = (n + block - 1) / block;
  sim_kernel<<<grid, block>>>(dQty, dBuy, dBidOff, dBidCnt, dBidPx, dBidSz,
                              dAskOff, dAskCnt, dAskPx, dAskSz, n, dBF, dVal);
  if ((err = cudaGetLastError())) return -(int)err;
  if ((err = cudaDeviceSynchronize())) return -(int)err;
  if ((err = cudaMemcpy(outFilled, dBF, nq, cudaMemcpyDeviceToHost))) return -(int)err;
  if ((err = cudaMemcpy(outValue, dVal, nq, cudaMemcpyDeviceToHost))) return -(int)err;
  return 0;
}
