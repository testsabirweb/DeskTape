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

#define CHECK(call) do { cudaError_t e = (call); if (e != cudaSuccess) return -(int)e; } while (0)

extern "C" int sim_run(const long long *qty, const int *buy,
                       const int *bidOff, const int *bidCnt,
                       const long long *bidPx, const long long *bidSz,
                       const int *askOff, const int *askCnt,
                       const long long *askPx, const long long *askSz,
                       int n, long long *outFilled, long long *outValue) {
  if (n <= 0) return 0;
  size_t nb = (size_t)n * sizeof(int);
  size_t nq = (size_t)n * sizeof(long long);
  int bidTotal = n > 0 ? bidOff[n - 1] + bidCnt[n - 1] : 0;
  int askTotal = n > 0 ? askOff[n - 1] + askCnt[n - 1] : 0;

  long long *dQty = 0, *dBF = 0, *dVal = 0, *dBidPx = 0, *dBidSz = 0, *dAskPx = 0, *dAskSz = 0;
  int *dBuy = 0, *dBidOff = 0, *dBidCnt = 0, *dAskOff = 0, *dAskCnt = 0;
  cudaError_t err = cudaSuccess;
  int block = 256;
  int grid = (n + block - 1) / block;

  err = cudaMalloc((void**)&dQty, nq); if (err) goto done;
  err = cudaMalloc((void**)&dBuy, nb); if (err) goto done;
  err = cudaMalloc((void**)&dBidOff, nb); if (err) goto done;
  err = cudaMalloc((void**)&dBidCnt, nb); if (err) goto done;
  err = cudaMalloc((void**)&dAskOff, nb); if (err) goto done;
  err = cudaMalloc((void**)&dAskCnt, nb); if (err) goto done;
  err = cudaMalloc((void**)&dBF, nq); if (err) goto done;
  err = cudaMalloc((void**)&dVal, nq); if (err) goto done;
  if (bidTotal > 0) {
    err = cudaMalloc((void**)&dBidPx, (size_t)bidTotal * sizeof(long long)); if (err) goto done;
    err = cudaMalloc((void**)&dBidSz, (size_t)bidTotal * sizeof(long long)); if (err) goto done;
  }
  if (askTotal > 0) {
    err = cudaMalloc((void**)&dAskPx, (size_t)askTotal * sizeof(long long)); if (err) goto done;
    err = cudaMalloc((void**)&dAskSz, (size_t)askTotal * sizeof(long long)); if (err) goto done;
  }

  err = cudaMemcpy(dQty, qty, nq, cudaMemcpyHostToDevice); if (err) goto done;
  err = cudaMemcpy(dBuy, buy, nb, cudaMemcpyHostToDevice); if (err) goto done;
  err = cudaMemcpy(dBidOff, bidOff, nb, cudaMemcpyHostToDevice); if (err) goto done;
  err = cudaMemcpy(dBidCnt, bidCnt, nb, cudaMemcpyHostToDevice); if (err) goto done;
  err = cudaMemcpy(dAskOff, askOff, nb, cudaMemcpyHostToDevice); if (err) goto done;
  err = cudaMemcpy(dAskCnt, askCnt, nb, cudaMemcpyHostToDevice); if (err) goto done;
  if (bidTotal > 0) {
    err = cudaMemcpy(dBidPx, bidPx, (size_t)bidTotal * sizeof(long long), cudaMemcpyHostToDevice); if (err) goto done;
    err = cudaMemcpy(dBidSz, bidSz, (size_t)bidTotal * sizeof(long long), cudaMemcpyHostToDevice); if (err) goto done;
  }
  if (askTotal > 0) {
    err = cudaMemcpy(dAskPx, askPx, (size_t)askTotal * sizeof(long long), cudaMemcpyHostToDevice); if (err) goto done;
    err = cudaMemcpy(dAskSz, askSz, (size_t)askTotal * sizeof(long long), cudaMemcpyHostToDevice); if (err) goto done;
  }

  sim_kernel<<<grid, block>>>(dQty, dBuy, dBidOff, dBidCnt, dBidPx, dBidSz,
                              dAskOff, dAskCnt, dAskPx, dAskSz, n, dBF, dVal);
  err = cudaGetLastError(); if (err) goto done;
  err = cudaDeviceSynchronize(); if (err) goto done;

  err = cudaMemcpy(outFilled, dBF, nq, cudaMemcpyDeviceToHost); if (err) goto done;
  err = cudaMemcpy(outValue, dVal, nq, cudaMemcpyDeviceToHost); if (err) goto done;

done:
  cudaFree(dQty); cudaFree(dBuy); cudaFree(dBidOff); cudaFree(dBidCnt);
  cudaFree(dAskOff); cudaFree(dAskCnt); cudaFree(dBF); cudaFree(dVal);
  cudaFree(dBidPx); cudaFree(dBidSz); cudaFree(dAskPx); cudaFree(dAskSz);
  return err == cudaSuccess ? 0 : -(int)err;
}
