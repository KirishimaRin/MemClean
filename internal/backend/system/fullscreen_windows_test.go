package system

import "testing"

func TestNotificationStateMapping(t *testing.T) {
	for state := uint32(0); state <= 8; state++ {
		if suppressForState(state) != (state == 2 || state == 3 || state == 4) {
			t.Errorf("notification state %d", state)
		}
	}
	if err := queryNotificationState.Find(); err != nil {
		t.Fatal(err)
	}
	if _, err := SuppressAutoClean(); err != nil {
		t.Logf("interactive Shell unavailable: %v", err)
	}
}
