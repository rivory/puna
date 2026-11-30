//go:build !darwin && !linux

package hardware

import "errors"

func detect(*Info) error {
	return errors.New("hardware: detection is not implemented on this OS")
}
