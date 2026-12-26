package store

import (
	"testing"

	"github.com/google/uuid"
)

func TestNormalizeConnectionString(t *testing.T) {
	got, err := normalizeConnectionString("Server=database,1433;Database=SamStarter;User Id=sa;Password=local-secret;TrustServerCertificate=True;MultipleActiveResultSets=True")
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"database:1433", "database=SamStarter", "encrypt=true", "TrustServerCertificate=true"} {
		if !contains(got, expected) {
			t.Errorf("connection string missing %q", expected)
		}
	}
	if contains(got, "MultipleActiveResultSets") {
		t.Fatal("unsupported ADO.NET options should not be forwarded")
	}
}

func contains(value, substring string) bool {
	for index := 0; index+len(substring) <= len(value); index++ {
		if value[index:index+len(substring)] == substring {
			return true
		}
	}
	return false
}

func TestMachineBelongsToCompany(t *testing.T) {
	if !machineBelongsToCompany(10, 10) {
		t.Fatal("machine in the requested company should be accepted")
	}
	if machineBelongsToCompany(10, 20) {
		t.Fatal("machine in a different company should be rejected")
	}
}

func TestValidateEnrollmentMachine(t *testing.T) {
	companyA := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	companyB := uuid.MustParse("22222222-2222-4222-8222-222222222222")

	if err := validateEnrollmentMachine(companyA, uuid.Nil, false); err != nil {
		t.Fatalf("new machine should be accepted: %v", err)
	}
	if err := validateEnrollmentMachine(companyA, companyA, false); err != nil {
		t.Fatalf("machine in the enrollment company should be accepted: %v", err)
	}
	if err := validateEnrollmentMachine(companyA, companyB, false); err == nil {
		t.Fatal("machine in a different company should be rejected")
	}
	if err := validateEnrollmentMachine(companyA, companyA, true); err == nil {
		t.Fatal("disabled machine should be rejected")
	}
}

func TestSupportedSoftwareStatus(t *testing.T) {
	for _, status := range []int{1, 2} {
		if !supportedSoftwareStatus(status) {
			t.Errorf("status %d should be supported", status)
		}
	}
	for _, status := range []int{0, 3, -1} {
		if supportedSoftwareStatus(status) {
			t.Errorf("status %d should not be supported", status)
		}
	}
}
