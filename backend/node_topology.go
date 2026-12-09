package main

import (
	"net"
	"net/http"
	"strings"
)

func topologyValue(value string) string {
	if value == "-" || strings.EqualFold(value, "-NA-") || strings.EqualFold(value, "NONE") {
		return ""
	}
	return value
}

func (a *application) serveNodeTopology(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if name == "" || len(name) > 255 {
		writeError(w, http.StatusBadRequest, "invalid_node_name", "Некорректное имя узла.")
		return
	}
	snapshot := a.nodeStatus.current(a.nodes)
	if node, ok := findTopologyNode(snapshot.Nodes, name); ok && node.topology.CPU != "" {
		writeJSON(w, http.StatusOK, node.topology)
		return
	}
	writeError(w, http.StatusNotFound, "node_topology_unavailable", "Топология узла недоступна.")
}

func findTopologyNode(nodes []nodeStatus, name string) (nodeStatus, bool) {
	var shortMatch nodeStatus
	shortMatches := 0
	for _, node := range nodes {
		if strings.EqualFold(node.Name, name) {
			return node, true
		}
		if !strings.Contains(name, ".") && net.ParseIP(node.Name) == nil {
			if short, _, _ := strings.Cut(node.Name, "."); strings.EqualFold(short, name) {
				shortMatch = node
				shortMatches++
			}
		}
	}
	return shortMatch, shortMatches == 1
}
