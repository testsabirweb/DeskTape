//go:build !cuda

package gpusim

// Run reports that this binary has no CUDA support; callers use RunCPU.
func Run(scenarios []Scenario) ([]Result, error) {
	return nil, ErrUnavailable
}
