package console

import (
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/provider/cloud"
	"github.com/elenaochkina/dbtest/provider/dbservice"
)

// database points at the database choices inside a workflow's config.
type database struct {
	cloud   *provider.CloudName
	service *provider.DBServiceName
	request *provider.ProvisionRequest
}

// defaultRequest returns 8 vCPU, a 200 GiB disk and Postgres 18, with the
// most memory up to 64 GiB that service offers at 8 vCPU.
func defaultRequest(service provider.DBServiceName) provider.ProvisionRequest {
	memory := 65536
	switch service {
	case provider.CloudSQL:
		memory = 53248 // 6.5 GiB per vCPU
	case provider.Neon:
		memory = 32768 // 4 GiB per compute unit
	}
	return provider.ProvisionRequest{VCPU: 8, MemoryMiB: memory, DiskGiB: 200, PostgresVersion: "18"}
}

// databaseSteps returns the cloud, database service and high availability steps.
func databaseSteps[C any](of func(*C) database) []step[C] {
	return []step[C]{{
		name:  "cloud",
		label: "cloud",
		options: func(form[C]) []string {
			var labels []string
			for _, name := range cloud.Names() {
				labels = append(labels, string(name))
			}
			return labels
		},
		get: func(f form[C]) string { return string(*of(&f.cfg).cloud) },
		set: func(f *form[C], text string) error {
			*of(&f.cfg).cloud = provider.CloudName(text)
			return nil
		},
	}, {
		name:  "database service",
		label: "database service",
		options: func(f form[C]) []string {
			var labels []string
			for _, name := range dbservice.Names() {
				if cloud.Supports(*of(&f.cfg).cloud, name) {
					labels = append(labels, string(name))
				}
			}
			return labels
		},
		get: func(f form[C]) string { return string(*of(&f.cfg).service) },
		set: func(f *form[C], text string) error {
			db := of(&f.cfg)
			*db.service = provider.DBServiceName(text)
			if f.customSize {
				db.request.HighAvailability = false
			} else {
				*db.request = defaultRequest(*db.service)
			}
			return nil
		},
	}, {
		name:  "high availability",
		label: "high availability",
		when: func(f form[C]) bool {
			registration, ok := dbservice.Get(*of(&f.cfg).service)
			return ok && registration.SupportsHighAvailability()
		},
		options: func(form[C]) []string { return []string{"no", "yes"} },
		get: func(f form[C]) string {
			if of(&f.cfg).request.HighAvailability {
				return "yes"
			}
			return "no"
		},
		set: func(f *form[C], text string) error {
			of(&f.cfg).request.HighAvailability = text == "yes"
			return nil
		},
	}}
}

// sizeSteps returns the size choice and the vCPU, memory and disk steps that
// "customize" opens.
func sizeSteps[C any](of func(*C) database) []step[C] {
	memory := step[C]{
		name:   "memory GiB",
		label:  "memory",
		kind:   decimal,
		custom: true,
		get: func(f form[C]) string {
			return strconv.FormatFloat(float64(of(&f.cfg).request.MemoryMiB)/1024, 'f', -1, 64)
		},
		set: func(f *form[C], text string) error {
			gib, err := strconv.ParseFloat(text, 64)
			if err != nil || gib <= 0 {
				return errors.New("enter a number above 0")
			}
			of(&f.cfg).request.MemoryMiB = int(math.Round(gib * 1024))
			return nil
		},
	}
	memory.show = func(f form[C]) string { return memory.get(f) + " GiB" }
	disk := wholeNumberStep("disk GiB", "disk", 0, func(cfg *C) *int { return &of(cfg).request.DiskGiB })
	disk.custom = true
	disk.hint = "0 uses the provider's default"
	disk.show = func(f form[C]) string {
		if size := of(&f.cfg).request.DiskGiB; size != 0 {
			return strconv.Itoa(size) + " GiB"
		}
		return "provider default"
	}
	return []step[C]{{
		name:    "size",
		options: func(form[C]) []string { return []string{"use defaults", "customize"} },
		get: func(f form[C]) string {
			if f.customSize {
				return "customize"
			}
			return "use defaults"
		},
		set: func(f *form[C], text string) error {
			f.customSize = text == "customize"
			return nil
		},
	}, {
		name:   "vCPU",
		label:  "vCPU",
		kind:   decimal,
		custom: true,
		get:    func(f form[C]) string { return strconv.FormatFloat(of(&f.cfg).request.VCPU, 'f', -1, 64) },
		set: func(f *form[C], text string) error {
			vcpu, err := strconv.ParseFloat(text, 64)
			if err != nil || vcpu <= 0 {
				return errors.New("enter a number above 0")
			}
			of(&f.cfg).request.VCPU = vcpu
			return nil
		},
	}, memory, disk}
}

// wholeNumberStep returns a step that stores a whole number of at least
// minimum in the field that field points at.
func wholeNumberStep[C any](name, label string, minimum int, field func(*C) *int) step[C] {
	return step[C]{
		name:  name,
		label: label,
		kind:  wholeNumber,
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
