package github

import "testing"

func FuzzPlanDelivery(f *testing.F) {
	f.Add("pull_request", []byte(`{"action":"opened","installation":{"id":1},"repository":{"id":2,"full_name":"o/r"},"pull_request":{"number":1,"state":"open","draft":false,"base":{"ref":"main","sha":"1111111111111111111111111111111111111111"},"head":{"ref":"f","sha":"2222222222222222222222222222222222222222"}}}`))
	f.Add("installation_repositories", []byte(`{"action":"added","installation":{"id":1},"repositories_added":[{"id":2,"full_name":"o/r"}]}`))
	f.Add("repository", []byte(`{"action":"renamed","installation":{"id":1},"repository":{"id":2,"full_name":"o/r2"}}`))
	f.Add("push", []byte(`{}`))
	f.Fuzz(func(t *testing.T, event string, body []byte) {
		d := &Delivery{Event: event, DeliveryID: "fuzz-id", Body: body}
		_, _ = PlanDelivery(d)
	})
}
