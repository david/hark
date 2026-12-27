package protocol

import "fmt"

// Version is the protocol that this package speaks, and all before it. It rises only when a runner that ignored what is
// new would do the wrong thing. A field or a type that it may ignore doesn't raise it.
//
// Version 2 added ConfigDir and ConfigFiles to a Start. A runner that ignored them would launch its runtime without the
// user's settings, perhaps on another account.
const Version = 2

// Check fails when program, a runner that speaks Version, can't serve a server that speaks version, and says which of
// them to update.
func Check(program string, version int) error {
	switch {
	case version > Version:
		return fmt.Errorf("%s speaks runner protocol %d and the hark server %d: update %[1]s", program, Version, version)
	case version < 1:
		return fmt.Errorf("%s speaks runner protocol %d and the hark server an unknown one: update the hark server", program, Version)
	}
	return nil
}
