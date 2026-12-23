//go:build !linux && !darwin && !windows

package engine

func ram() (total, free int64) { return 0, 0 }
func queryGPU() GPU            { return queryNVIDIA() }
func processRAM(pid int) int64 { return 0 }
