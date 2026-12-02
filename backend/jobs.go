package main

type job struct {
	ID     int     `json:"id"`
	Name   string  `json:"name"`
	Status string  `json:"status"`
	Queue  *string `json:"queue"`
	Slots  int     `json:"slots"`
}

var computeQueue = "compute.q"

var demoJobs = []job{
	{ID: 1042, Name: "mesh-solve", Status: "running", Queue: &computeQueue, Slots: 16},
	{ID: 1041, Name: "sample-analysis", Status: "running", Queue: &computeQueue, Slots: 4},
	{ID: 1040, Name: "daily-report", Status: "pending", Slots: 1},
	{ID: 1039, Name: "preprocess", Status: "error", Slots: 2},
}
