package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"
)

// The caller pins a single agent for this route and HA term. Never send
// an acknowledgement via a pool that may already have switched targets.
func (s *metricsStore) drainBuffer(ctx context.Context, c *agentClient) {
	for ctx.Err() == nil {
		attempt, cancel := context.WithTimeout(ctx, 15*time.Second)
		more, err := s.replayBatch(attempt, c)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "agent metric replay failed", "error", err)
		}
		delay := 10 * time.Second
		if more && err == nil {
			delay = 50 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (s *metricsStore) replayBatch(ctx context.Context, c *agentClient) (bool, error) {
	raw, err := c.call(ctx, "metrics", agentRequest{}, bufferMaxBody)
	if err != nil {
		return false, err
	}
	var batch metricBatch
	if err = json.Unmarshal(raw, &batch); err != nil {
		return false, err
	}
	if batch.Token == "" && len(batch.Rows) == 0 {
		return false, nil
	}
	if !validBatchToken(batch.Token) || len(batch.Rows) == 0 || len(batch.Rows) > bufferBatchSize || batch.At <= 0 || batch.At > time.Now().Add(time.Minute).Unix() || c.cluster != s.cfg.clusterID {
		return false, errors.New("invalid agent metric batch")
	}
	rows := make([]metricRow[json.RawMessage], 0, len(batch.Rows))
	for _, r := range batch.Rows {
		if r.Name == "" || len(r.Data) == 0 || r.Data[0] != '{' {
			return false, errors.New("invalid agent metric record")
		}
		var v any
		switch batch.Kind {
		case nodeMetricKind:
			v = &nodeMetric{}
		case queueMetricKind:
			v = &queueMetric{}
		default:
			return false, errors.New("invalid metric kind")
		}
		if err = json.Unmarshal(r.Data, v); err != nil {
			return false, err
		}
		data, err := json.Marshal(v)
		if err != nil {
			return false, err
		}
		rows = append(rows, metricRow[json.RawMessage]{name: r.Name, data: data})
	}
	writeCtx, cancel := context.WithTimeout(ctx, metricsTimeout)
	defer cancel()
	if err = writeMetrics(writeCtx, s, batch.Kind, time.Unix(batch.At, 0), rows); err != nil {
		return false, err
	}
	_, err = c.call(ctx, "metrics-ack", agentRequest{Args: []string{batch.Token}}, 1024)
	return true, err
}
