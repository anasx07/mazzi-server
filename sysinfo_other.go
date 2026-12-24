//go:build !linux

package main

type cpuSample struct {
	idle  uint64
	total uint64
}

func readCPUSample() (cpuSample, bool) {
	return cpuSample{}, false
}

func readMemInfo() (usedBytes, totalBytes uint64) {
	return 0, 0
}

func readDiskInfo(path string) (usedBytes, totalBytes uint64) {
	return 0, 0
}

func readOSUptimeSec() uint64 {
	return 0
}
