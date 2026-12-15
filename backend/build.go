package main

import "ageui/internal/buildinfo"

// Nix injects a revision because its source tree has no Git metadata.
var buildRevision string

var buildID = buildinfo.ID(buildRevision)
