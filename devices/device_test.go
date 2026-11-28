package devices

import (
	"testing"

	"watch-power-bt/conf"
)

func TestNew(t *testing.T) {

	t.Run("creates the device of the configuration", func(t *testing.T) {

		tests := []struct {
			name string
			cfg  conf.DeviceConf
			want interface{}
		}{
			{"inverter", conf.InverterBtConf{Mac: "00:00:00:00:00:00"}, &invertorBtDevice{}},
			{"jk bms", conf.JkBmsBtConf{Mac: "00:00:00:00:00:00", Protocol: "jk02_24s"}, &jkBmsBtDevice{}},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {

				got, err := New(tt.cfg, discardLog)

				if err != nil {
					t.Fatal(err)
				}

				switch tt.want.(type) {
				case *invertorBtDevice:
					if _, ok := got.(*invertorBtDevice); !ok {
						t.Errorf("got %T", got)
					}
				case *jkBmsBtDevice:
					if _, ok := got.(*jkBmsBtDevice); !ok {
						t.Errorf("got %T", got)
					}
				}
			})
		}
	})

	t.Run("passes on the error of the device", func(t *testing.T) {

		if _, err := New(conf.JkBmsBtConf{Protocol: "unknown"}, discardLog); err == nil {
			t.Error("expected an error")
		}
	})

	t.Run("no configuration", func(t *testing.T) {

		if _, err := New(nil, discardLog); err == nil {
			t.Error("expected an error")
		}
	})
}
