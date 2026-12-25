package azuredevops

import (
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

func TestPlanDeliveryValidationAndUnsupported(t *testing.T) {
	if _, err := PlanDelivery(nil); err == nil {
		t.Fatal("nil delivery must fail")
	}
	for _, bad := range []*forge.Delivery{
		{Forge: Forge, DeliveryID: "", Event: "git.pullrequest.created", Body: []byte(`{}`)},
		{Forge: Forge, DeliveryID: "id", Event: "", Body: []byte(`{}`)},
		{Forge: Forge, DeliveryID: "id", Event: "git.pullrequest.created", Body: nil},
	} {
		if _, err := PlanDelivery(bad); err == nil {
			t.Fatalf("malformed delivery %+v accepted", bad)
		}
	}
	plan, err := PlanDelivery(&forge.Delivery{Forge: Forge, DeliveryID: "id", Event: "git.push", Body: []byte(`{}`)})
	if err != nil || plan.Action != forge.ActionIgnore || !strings.Contains(plan.Reason, "git.push") {
		t.Fatalf("unsupported plan = %+v err=%v", plan, err)
	}
}
