//go:build !darwin

package main

func markTray(bool) {}

func placeWindow(uintptr, float64, float64, float64) {}

func floatOverMenuBar(uintptr) {}
