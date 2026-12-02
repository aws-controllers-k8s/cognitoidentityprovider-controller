package user_pool

import (
	"testing"

	svcapitypes "github.com/aws-controllers-k8s/cognitoidentityprovider-controller/apis/v1alpha1"
	"github.com/aws/aws-sdk-go-v2/aws"
	svcsdktypes "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
)

func acrLevels(values ...string) map[string]svcsdktypes.AcrLevelConfigType {
	acr := map[string]svcsdktypes.AcrLevelConfigType{}
	for i, v := range values {
		acr["Level"+string(rune('1'+i))] = svcsdktypes.AcrLevelConfigType{AcrValue: aws.String(v)}
	}
	return acr
}

func TestIsDefaultAcrConfiguration(t *testing.T) {
	tests := []struct {
		name string
		acr  map[string]svcsdktypes.AcrLevelConfigType
		want bool
	}{
		{"nil", nil, false},
		{"defaults", acrLevels("urn:cognito:loa:1", "urn:cognito:loa:2", "urn:cognito:loa:3", "urn:cognito:loa:4"), true},
		{"custom level", acrLevels("urn:cognito:loa:1", "custom", "urn:cognito:loa:3", "urn:cognito:loa:4"), false},
		{"empty", map[string]svcsdktypes.AcrLevelConfigType{}, false},
		{"partial defaults", acrLevels("urn:cognito:loa:1", "urn:cognito:loa:2", "urn:cognito:loa:3"), true},
		{"single default", map[string]svcsdktypes.AcrLevelConfigType{
			"Level2": {AcrValue: aws.String("urn:cognito:loa:2")},
		}, true},
		{"default value on wrong level", map[string]svcsdktypes.AcrLevelConfigType{
			"Level2": {AcrValue: aws.String("urn:cognito:loa:1")},
		}, false},
		{"unknown level key", map[string]svcsdktypes.AcrLevelConfigType{
			"Foo": {AcrValue: aws.String("urn:cognito:loa:1")},
		}, false},
		{"nil value", map[string]svcsdktypes.AcrLevelConfigType{
			"Level1": {}, "Level2": {}, "Level3": {}, "Level4": {},
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isDefaultAcrConfiguration(tt.acr); got != tt.want {
				t.Errorf("isDefaultAcrConfiguration() = %v, want %v", got, tt.want)
			}
		})
	}
}

func crdAcrLevels(levels ...string) map[string]*svcapitypes.AcrLevelConfigType {
	acr := map[string]*svcapitypes.AcrLevelConfigType{}
	for _, l := range levels {
		acr[l] = &svcapitypes.AcrLevelConfigType{AcrValue: aws.String("value-" + l)}
	}
	return acr
}

func TestFilterAcrConfigurationToDeclared(t *testing.T) {
	observed := crdAcrLevels("Level1", "Level2", "Level3", "Level4")
	tests := []struct {
		name     string
		declared map[string]*svcapitypes.AcrLevelConfigType
		observed map[string]*svcapitypes.AcrLevelConfigType
		want     []string
	}{
		{"nothing declared keeps all observed", nil, observed, []string{"Level1", "Level2", "Level3", "Level4"}},
		{"partial declared", crdAcrLevels("Level2"), observed, []string{"Level2"}},
		{"declared level missing from observed", crdAcrLevels("Level2", "Level5"), observed, []string{"Level2"}},
		{"nil observed", crdAcrLevels("Level2"), nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := filterAcrConfigurationToDeclared(tt.declared, tt.observed)
			if len(got) != len(tt.want) {
				t.Fatalf("got %d levels, want %d", len(got), len(tt.want))
			}
			for _, l := range tt.want {
				if got[l] != tt.observed[l] {
					t.Errorf("level %s not carried over from observed", l)
				}
			}
		})
	}
}
