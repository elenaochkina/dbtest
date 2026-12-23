package aws

import (
	"errors"
	"testing"

	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
)

func TestIsMissing(t *testing.T) {
	if isMissing(nil) {
		t.Error("isMissing(nil) = true")
	}
	if !isMissing(&ecstypes.ResourceNotFoundException{}) {
		t.Error("isMissing(ResourceNotFoundException) = false")
	}
	if isMissing(errors.New("throttled")) {
		t.Error("isMissing(throttled) = true")
	}
}
