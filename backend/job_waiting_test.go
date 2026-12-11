package main

import (
	"reflect"
	"testing"
)

func TestSummarizeJobWaiting(t *testing.T) {
	for _, tc := range []struct {
		name, output string
		held         bool
		want         []jobWaitingReason
	}{
		{
			name: "wrapped host memory explains target despite full slots",
			output: `queue instance "compute.q@node1" dropped because it is full
queue instance "compute.q@node2" dropped because host slots are full
All queues dropped because of overload or full
(-l hostname=node-c04,m_mem_free=1500G,versionOS=8|7) cannot run at host "node-c04" because
it offers only hc:m_mem_free=515.747G
private scheduler diagnostics`,
			want: []jobWaitingReason{{Key: "jobWaitingHostMemory", Values: map[string]string{
				"host": "node-c04", "resource": "m_mem_free", "requested": "1500G", "available": "515.747G",
			}}},
		},
		{
			name: "repeated queue instances and parallel environments are counted once",
			output: `queue instance "compute.q@node1" dropped because it is full
queue instance "compute.q@node1" dropped because it is full
queue instance "compute.q@node2" dropped because host slots are full
cannot run in PE "threads" because the resource requirements cannot be fulfilled
cannot run in PE "threads" because the resource requirements cannot be fulfilled
Job is in hold state`,
			want: []jobWaitingReason{
				{Key: "jobWaitingHold"},
				{Key: "jobWaitingSlots", Count: 2},
				{Key: "jobWaitingParallel", Environment: "threads"},
			},
		},
		{name: "held without scheduler information", held: true, want: []jobWaitingReason{{Key: "jobWaitingHold"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := summarizeJobWaiting(tc.output, tc.held); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
