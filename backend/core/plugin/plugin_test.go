package plugin

import (
	"testing"

	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

func TestANameThatIsNoModuleIsOff(t *testing.T) {
	store := settings.NewStore(nil, "")
	r := New(store)
	if err := store.Register(r.Section); err != nil {
		t.Fatal(err)
	}
	r.Builtin("workspace")
	r.Declare("probe", Info{Title: "Probe"}, Owned{})

	if !r.On("workspace") {
		t.Error("built-in module should be on")
	}
	if r.On("probe") {
		t.Error("disabled plugin should be off")
	}
	if r.On("prob") {
		t.Error("unknown module name should be off")
	}
}
