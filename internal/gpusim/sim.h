#ifndef DESKTAPE_SIM_H
#define DESKTAPE_SIM_H

#ifdef __cplusplus
extern "C" {
#endif

/* Returns 0 on success, negative on a CUDA error. */
int sim_run(const long long *qty, const int *buy,
            const int *bidOff, const int *bidCnt,
            const long long *bidPx, const long long *bidSz,
            const int *askOff, const int *askCnt,
            const long long *askPx, const long long *askSz,
            int n, long long *outFilled, long long *outValue);

#ifdef __cplusplus
}
#endif

#endif
