package agent

import "context"

// Delivery says how a prompt that arrives while a turn is active reaches
// the model.
//
// Steering is the default: the prompt is folded into the running turn at
// its next tool boundary, so "stop, wrong file" lands while the agent can
// still change course. Queueing holds the prompt until the turn ends and
// then runs it as its own turn, which is what the user asks for when the
// next step has to wait.
type Delivery uint8

const (
	// DeliverySteer folds the prompt into the running turn at its next
	// tool boundary.
	DeliverySteer Delivery = iota
	// DeliveryQueue holds the prompt until the running turn ends, then
	// runs it as its own turn.
	DeliveryQueue
)

// deliveryKey is the context key carrying a call's delivery.
type deliveryKey struct{}

// WithDelivery marks a prompt submitted through this context as steering
// or queueing. The zero value is steering, so callers that never mark a
// delivery keep the old follow-up behavior.
func WithDelivery(ctx context.Context, delivery Delivery) context.Context {
	return context.WithValue(ctx, deliveryKey{}, delivery)
}

// DeliveryFromContext reports the delivery marked on ctx, steering when
// the context says nothing.
func DeliveryFromContext(ctx context.Context) Delivery {
	if delivery, ok := ctx.Value(deliveryKey{}).(Delivery); ok {
		return delivery
	}
	return DeliverySteer
}

// String names the delivery for logs and protocol fields.
func (d Delivery) String() string {
	if d == DeliveryQueue {
		return "queue"
	}
	return "steer"
}

// ParseDelivery reads the protocol spelling of a delivery. Anything that
// is not an explicit queue request steers, so an older peer's empty field
// keeps the default.
func ParseDelivery(s string) Delivery {
	if s == "queue" {
		return DeliveryQueue
	}
	return DeliverySteer
}
