package devices

import (
	"context"
	"fmt"
	"log"
	"time"

	"tinygo.org/x/bluetooth"
)

// The Bluetooth LE logic that does not depend on a device: finding and connecting to a device by its address
// and finding its characteristics.

// btLog is the logger of the Bluetooth operations, every message starts with "bt: ".
var btLog = log.New(log.Writer(), "bt: ", log.LstdFlags|log.Lmsgprefix)

// btSetup lets one device at a time be found and connected. Several streams start together, and the
// Bluetooth stack does not allow two discoveries at once.
var btSetup = make(chan struct{}, 1)

// lockSetup waits until no other device is being found and connected and returns the function that
// ends the wait of the next one. It returns the error of ctx if that is done first.
func lockSetup(ctx context.Context) (unlock func(), err error) {

	select {
	case btSetup <- struct{}{}:
		return func() { <-btSetup }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// btConnect finds the device with the address, connects to it and returns it. It does not pair, it only
// connects, trying up to attempts times with a second in between. Only one device at a time is found and
// connected, see lockSetup.
func btConnect(ctx context.Context, address string, discoveryTimeout time.Duration, attempts int) (bluetooth.Device, error) {

	mac, err := bluetooth.ParseMAC(address)

	if err != nil {
		return bluetooth.Device{}, fmt.Errorf("invalid address %q: %w", address, err)
	}

	unlock, err := lockSetup(ctx)

	if err != nil {
		return bluetooth.Device{}, err
	}

	defer unlock()

	adapter := bluetooth.DefaultAdapter

	err = adapter.Enable()

	if err != nil {
		return bluetooth.Device{}, fmt.Errorf("enable the Bluetooth adapter: %w", err)
	}

	err = btFindDevice(ctx, adapter, mac, discoveryTimeout)

	if err != nil {
		return bluetooth.Device{}, err
	}

	btLog.Print("Connecting...")

	for attempt := 1; ; attempt++ {

		dev, err := adapter.Connect(bluetooth.Address{MACAddress: bluetooth.NewMACAddress(mac, false)}, bluetooth.ConnectionParams{})

		if err == nil {
			btLog.Print("Connected!")

			return dev, nil
		}

		if attempt >= attempts {
			return bluetooth.Device{}, fmt.Errorf("connect to %s failed after %d attempts: %w", address, attempt, err)
		}

		if err := btSleep(ctx, time.Second); err != nil {
			return bluetooth.Device{}, err
		}
	}
}

// btFindDevice scans until the device with the address is seen, so that the Bluetooth stack
// knows it and it can be connected to.
func btFindDevice(ctx context.Context, adapter *bluetooth.Adapter, mac bluetooth.MAC, discoveryTimeout time.Duration) error {

	btLog.Print("Discovering...")

	found := make(chan struct{}, 1)
	scanned := make(chan error, 1)

	go func() {
		scanned <- adapter.Scan(func(_ *bluetooth.Adapter, result bluetooth.ScanResult) {

			if result.Address.MAC != mac {
				return
			}

			select {
			case found <- struct{}{}:
			default:
			}
		})
	}()

	timeout := time.NewTimer(discoveryTimeout)
	defer timeout.Stop()

	select {

	case <-found:
		btLog.Print("Found!")

	case err := <-scanned:
		// The scan ended on its own, which only happens when it failed.
		return fmt.Errorf("discovery stopped before device %s was found: %w", mac, err)

	case <-timeout.C:
		btStopScan(adapter, scanned)
		return fmt.Errorf("device %s not found", mac)

	case <-ctx.Done():
		btStopScan(adapter, scanned)
		return ctx.Err()
	}

	return btStopScan(adapter, scanned)
}

// btStopScan stops the scan and waits until Scan has returned.
func btStopScan(adapter *bluetooth.Adapter, scanned <-chan error) error {

	err := adapter.StopScan()

	if err != nil {
		return fmt.Errorf("stop discovery: %w", err)
	}

	<-scanned

	return nil
}

// btFindCharacteristics waits until the Bluetooth stack has resolved the GATT services of the freshly
// connected device and returns the characteristics with the UUID. There can be more than one.
func btFindCharacteristics(ctx context.Context, dev bluetooth.Device, uuid string, servicesTimeout time.Duration) ([]bluetooth.DeviceCharacteristic, error) {

	type result struct {
		chars []bluetooth.DeviceCharacteristic
		err   error
	}

	// The discovery cannot be cancelled. When it is given up on, it ends on its own later and its
	// result is dropped.
	found := make(chan result, 1)

	go func() {
		chars, err := btDiscoverCharacteristics(dev, uuid)
		found <- result{chars, err}
	}()

	timeout := time.NewTimer(servicesTimeout)
	defer timeout.Stop()

	select {

	case r := <-found:
		return r.chars, r.err

	case <-timeout.C:
		return nil, fmt.Errorf("timeout waiting for the services of the device")

	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// btDiscoverCharacteristics looks for the characteristics with the UUID in the services of the device.
// A device can have several with the same UUID, like the newer BLE module of the JK BMS.
func btDiscoverCharacteristics(dev bluetooth.Device, uuid string) ([]bluetooth.DeviceCharacteristic, error) {

	want, err := bluetooth.ParseUUID(uuid)

	if err != nil {
		return nil, err
	}

	services, err := dev.DiscoverServices(nil)

	if err != nil {
		return nil, fmt.Errorf("discover services: %w", err)
	}

	var (
		matching []bluetooth.DeviceCharacteristic
		found    []string
	)

	for _, service := range services {

		chars, err := service.DiscoverCharacteristics(nil)

		if err != nil {
			return nil, fmt.Errorf("discover characteristics of service %s: %w", service.UUID(), err)
		}

		for _, char := range chars {

			if char.UUID() == want {
				matching = append(matching, char)
			}

			found = append(found, char.UUID().String())
		}
	}

	if len(matching) == 0 {
		return nil, fmt.Errorf("characteristic %s not found, device has: %v", uuid, found)
	}

	return matching, nil
}

// btNotifyTo returns the callback for the notifications of a characteristic. It logs the size of every
// notification, not its data, and sends a copy of the data to values, until done is closed, so that a
// reader that has stopped does not block the Bluetooth stack.
func btNotifyTo(values chan<- []byte, done <-chan struct{}) func(buf []byte) {

	return func(buf []byte) {

		btLog.Printf("Notification: %d bytes", len(buf))

		// The stack may reuse buf after the callback returns.
		value := append([]byte(nil), buf...)

		select {
		case values <- value:
		case <-done:
		}
	}
}

// btWrite writes the data to the characteristic without waiting for a response and logs the size of
// it, not the data, so that everything that is sent to a device can be seen.
func btWrite(char bluetooth.DeviceCharacteristic, data []byte) error {

	btLog.Printf("Writing %d bytes", len(data))

	_, err := char.WriteWithoutResponse(data)

	return err
}

// btSleep waits for d. It returns the error of ctx if that is done first.
func btSleep(ctx context.Context, d time.Duration) error {

	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
