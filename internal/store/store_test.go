package store

import "testing"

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
