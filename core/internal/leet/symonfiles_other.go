//go:build !linux && !darwin

package leet

func writableRunFiles(int32) []string { return nil }

const runReadFlags = 0
