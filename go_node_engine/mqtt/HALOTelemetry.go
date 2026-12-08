package mqtt

import (
	"encoding/json"
	"errors"
	"fmt"
	"go_node_engine/balancing"
	"go_node_engine/logger"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// ReportHALOTelemetry reuses the worker identity, broker and balancing report
// topic. It does not add a listener, MQTT connection, database field or timer.
func ReportHALOTelemetry(window balancing.HALOTelemetryWindow) error {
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

// Both worker daemons receive the same policy topic using their existing MQTT
// clients: NodeEngine reads probe targets, NetManager reads destination weights.
func balancingUpdateHandler(_ mqtt.Client, message mqtt.Message) {
	var update *balancing.ProbeUpdate
	if err := json.Unmarshal(message.Payload(), &update); err != nil || update == nil {
		logger.ErrorLogger().Print("Invalid HALO probe update; keeping current targets")
		return
	}
	if err := balancing.Telemetry.ApplyTargets(*update); err != nil {
		logger.WarnLogger().Printf("HALO rejected probe targets: %v", err)
	}
}
