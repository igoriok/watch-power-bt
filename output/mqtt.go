package output

import (
	"encoding/json"
	"log"
	"log/slog"
	"os"

	"watch-power-bt/metrics"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

type mqttOutput struct {
	client mqtt.Client
	topic  string
	qos    byte
	logger *slog.Logger
}

func init() {
	mqtt.ERROR = log.New(os.Stderr, "[ERROR] ", 0)
	mqtt.CRITICAL = log.New(os.Stderr, "[CRITICAL] ", 0)
	mqtt.WARN = log.New(os.Stderr, "[WARN] ", 0)
	mqtt.DEBUG = log.New(os.Stderr, "[DEBUG] ", 0)
}

func NewMqttOutput(server string, topic string, logger *slog.Logger) Output {
	return &mqttOutput{
		client: newClient(server),
		topic:  topic,
		logger: logger,
	}
}

func (output *mqttOutput) Write(list []metrics.Metric) error {

	body, err := json.Marshal(metrics.Values(list))

	if err != nil {
		return err
	}

	err = output.connect()

	if err != nil {
		return err
	}

	defer output.disconnect()

	return output.publish(body)
}

func (output *mqttOutput) connect() error {

	output.logger.Debug("Connecting to the MQTT broker")

	t := output.client.Connect()

	if t.Wait() && t.Error() != nil {
		return t.Error()
	}

	output.logger.Debug("Connected to the MQTT broker")

	return nil
}

func (output *mqttOutput) disconnect() {
	output.client.Disconnect(100)
}

func (output *mqttOutput) publish(data interface{}) error {

	output.logger.Debug("Publishing", "topic", output.topic)

	t := output.client.Publish(output.topic, output.qos, false, data)

	if t.Wait() && t.Error() != nil {
		return t.Error()
	}

	output.logger.Debug("Published", "topic", output.topic)

	return nil
}

func newClient(server string) mqtt.Client {

	config := mqtt.NewClientOptions().AddBroker(server)
	client := mqtt.NewClient(config)

	return client
}
