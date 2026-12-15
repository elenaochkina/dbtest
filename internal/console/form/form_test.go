package form

import "github.com/elenaochkina/dbtest/internal/service"

// press applies keys to current as the console does, without the menu and
// quit keys, and returns the form and the workflows its last step returned.
// After a workflow is returned the form is nil, as the console closes it.
func press(current Form, keys ...string) (Form, []service.Workflow) {
	var started []service.Workflow
	for _, key := range keys {
		switch key {
		case "up":
			current = current.Move(-1)
		case "down":
			current = current.Move(1)
		case "enter":
			next, workflow := current.Next()
			if workflow != nil {
				started = append(started, *workflow)
				next = nil
			}
			current = next
		case "esc":
			current = current.Back()
		case "backspace":
			current = current.Erase()
		default:
			current = current.TypeText(key)
		}
	}
	return current, started
}
