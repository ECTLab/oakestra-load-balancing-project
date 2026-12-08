package mqtt

import (
	"encoding/json"
	"errors"
	"fmt"
	"go_node_engine/model"
	"time"
)

// ReportHALOTelemetry reuses the worker identity, broker and balancing report
// topic. It does not add a listener, MQTT connection, database field or timer.
func ReportHALOTelemetry(window model.HALOTelemetryWindow) error {
	mqttClientMu.RLock()
	client := mainMqttClient
	mqttClientMu.RUnlock()
	if client == nil || !client.IsConnectionOpen() {
		return errors.New("MQTT is not connected")
	}
	payload, err := json.Marshal(window)
	if err != nil {
		return err
	}
	token := client.Publish(fmt.Sprintf("nodes/%s/net/balancing/report", clientID), 1, false, payload)
	if !token.WaitTimeout(2 * time.Second) {
		return errors.New("HALO MQTT publication timed out")
	}
	return token.Error()
}
