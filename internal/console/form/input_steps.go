package form

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// integerStep returns a step that stores a whole number of at least
// minimum in the field that field points at.
func integerStep[C any](name, label string, minimum int, field func(*C) *int) step[C] {
	return step[C]{
		name:  name,
		label: label,
		kind:  integer,
		get:   func(f form[C]) string { return strconv.Itoa(*field(&f.cfg)) },
		set: func(f *form[C], text string) error {
			number, err := strconv.Atoi(text)
			if err != nil || number < minimum {
				return fmt.Errorf("enter a whole number, %d or more", minimum)
			}
			*field(&f.cfg) = number
			return nil
		},
	}
}

// durationStep returns a step that stores a duration of at least minimum,
// typed as 30s, 10m or 1h30m, in the field that field points at.
func durationStep[C any](name, label string, minimum time.Duration, field func(*C) *time.Duration) step[C] {
	return step[C]{
		name:  name,
		label: label,
		kind:  duration,
		get:   func(f form[C]) string { return formatDuration(*field(&f.cfg)) },
		set: func(f *form[C], text string) error {
			value, err := time.ParseDuration(text)
			if err != nil || value < minimum {
				return fmt.Errorf("enter a duration of %s or more, such as 30s, 10m or 1h", formatDuration(minimum))
			}
			*field(&f.cfg) = value
			return nil
		},
	}
}

// formatDuration returns d as time.Duration's String does, without zero
// minutes and seconds: 10m, 1h, 1h30m.
func formatDuration(d time.Duration) string {
	text := d.String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}

// decimalStep returns a step that stores a number of at least minimum, typed
// as 0.95, in the field that field points at.
func decimalStep[C any](name, label string, minimum float64, field func(*C) *float64) step[C] {
	return step[C]{
		name:  name,
		label: label,
		kind:  decimal,
		get:   func(f form[C]) string { return strconv.FormatFloat(*field(&f.cfg), 'f', -1, 64) },
		set: func(f *form[C], text string) error {
			number, err := strconv.ParseFloat(text, 64)
			if err != nil || number < minimum {
				return fmt.Errorf("enter a number, %s or more", strconv.FormatFloat(minimum, 'f', -1, 64))
			}
			*field(&f.cfg) = number
			return nil
		},
	}
}

// clientListStep returns a step that stores client counts of 1 or more,
// typed as 8,32,128, in the field that field points at.
func clientListStep[C any](name, label string, field func(*C) *[]int) step[C] {
	return step[C]{
		name:  name,
		label: label,
		kind:  integerList,
		get: func(f form[C]) string {
			var texts []string
			for _, clients := range *field(&f.cfg) {
				texts = append(texts, strconv.Itoa(clients))
			}
			return strings.Join(texts, ",")
		},
		set: func(f *form[C], text string) error {
			var list []int
			for _, part := range strings.Split(text, ",") {
				clients, err := strconv.Atoi(part)
				if err != nil || clients < 1 {
					return errors.New("enter client counts of 1 or more, separated by commas, such as 8,32,128")
				}
				list = append(list, clients)
			}
			*field(&f.cfg) = list
			return nil
		},
	}
}
