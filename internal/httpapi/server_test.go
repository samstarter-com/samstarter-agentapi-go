package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type fakeBackend struct {
	readyErr      error
	enrollmentErr error
	verifyErr     error
	mutationErr   error
	company       uuid.UUID
	machine       MachineRequest
	called        map[string]int
}

func (backend *fakeBackend) Ready(context.Context) error { return backend.readyErr }
func (backend *fakeBackend) StartEnrollment(_ context.Context, request EnrollmentStartRequest) (EnrollmentStartResponse, error) {
	backend.count("enrollment.start")
	if backend.enrollmentErr != nil {
		return EnrollmentStartResponse{}, backend.enrollmentErr
	}
	machineID := request.MachineUniqueID
	if machineID == uuid.Nil {
		machineID = uuid.MustParse("11111111-1111-4111-8111-111111111111")
	}
	return EnrollmentStartResponse{Response: Response{Code: 0, UniqueID: machineID}, CompanyUniqueID: uuid.MustParse("22222222-2222-4222-8222-222222222222"), MachineUniqueID: machineID, Credential: "test-credential", CredentialExpiresAt: time.Now().Add(time.Hour)}, nil
}
func (backend *fakeBackend) VerifyAgentRequest(context.Context, string, string, string, string, string, string, string, string) (AgentAuth, error) {
	backend.count("agent.verify")
	if backend.verifyErr != nil {
		return AgentAuth{}, backend.verifyErr
	}
	return AgentAuth{CompanyUniqueID: uuid.MustParse("22222222-2222-4222-8222-222222222222"), MachineUniqueID: uuid.MustParse("11111111-1111-4111-8111-111111111111")}, nil
}
func (backend *fakeBackend) CheckCompany(_ context.Context, id uuid.UUID) (int, error) {
	backend.count("company")
	backend.company = id
	return 0, nil
}
func (backend *fakeBackend) AddMachine(_ context.Context, request MachineRequest) (Response, error) {
	backend.count("machine.put")
	backend.machine = request
	if backend.mutationErr != nil {
		return Response{Code: 1}, backend.mutationErr
	}
	return Response{Code: 0, UniqueID: uuid.MustParse("11111111-1111-4111-8111-111111111111")}, nil
}
func (backend *fakeBackend) GetMachineData(context.Context, uuid.UUID) (DataResponse, error) {
	backend.count("machine.get")
	return DataResponse{Response: Response{Code: 0}, ObservedProcesses: []ObservedProcess{}}, nil
}
func (backend *fakeBackend) SetMachineActivity(context.Context, uuid.UUID) (Response, error) {
	backend.count("machine.activity")
	return Response{Code: 0}, nil
}
func (backend *fakeBackend) SetSoftware(context.Context, SoftwareRequest) (Response, error) {
	backend.count("software")
	return Response{Code: 0}, nil
}
func (backend *fakeBackend) SetOperationSystem(context.Context, OperationSystemRequest) (Response, error) {
	backend.count("operatingSystem")
	return Response{Code: 0}, nil
}
func (backend *fakeBackend) SetOperationMode(context.Context, OperationModeRequest) (Response, error) {
	backend.count("operationMode")
	return Response{Code: 0}, nil
}
func (backend *fakeBackend) SetUser(context.Context, UserRequest) (Response, error) {
	backend.count("user")
	return Response{Code: 0}, nil
}
func (backend *fakeBackend) SetProcess(context.Context, ProcessRequest) (Response, error) {
	backend.count("process")
	return Response{Code: 0}, nil
}

func (backend *fakeBackend) count(operation string) {
	if backend.called == nil {
		backend.called = make(map[string]int)
	}
	backend.called[operation]++
}

func TestProbeEndpoints(t *testing.T) {
	backend := &fakeBackend{}
	handler := New(backend)
	for _, test := range []struct{ path, body string }{
		{"/healthz", "Healthy"},
		{"/livez", "Alive"},
		{"/readyz", "Ready"},
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, test.path, nil))
		if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != test.body {
			t.Errorf("GET %s = %d %q", test.path, response.Code, response.Body.String())
		}
	}
	backend.readyErr = errors.New("database unavailable")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("unready database returned HTTP %d", response.Code)
	}
}

func TestLegacyRoutesAndJSONContract(t *testing.T) {
	backend := &fakeBackend{}
	handler := New(backend)
	companyID := "22222222-2222-4222-8222-222222222222"
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/agent/api/companies/check/"+companyID+"?api-version=1.0", nil))
	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != "0" || backend.company.String() != companyID {
		t.Fatalf("company check response: %d %q, id %s", response.Code, response.Body.String(), backend.company)
	}

	body := `{"machine":{"companyUniqueId":"` + companyID + `","name":"test","processor":{"manufacturer":{"name":"cpu"}},"networkAdapters":[]}}`
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPut, "/agent/api/machines", strings.NewReader(body)))
	if response.Code != http.StatusOK || backend.machine.Machine.Name != "test" {
		t.Fatalf("machine response: %d %s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), `"uniqueId":"11111111-1111-4111-8111-111111111111"`) {
		t.Fatalf("legacy response field missing: %s", response.Body.String())
	}
}

func TestAllAgentRoutesReachBackend(t *testing.T) {
	backend := &fakeBackend{}
	handler := New(backend)
	machineID := "11111111-1111-4111-8111-111111111111"
	requests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/agent/api/machines/" + machineID + "?api-version=1.0", ""},
		{http.MethodPost, "/agent/api/machines/activity/" + machineID, ""},
		{http.MethodPut, "/agent/api/softwares", `{"machineUniqueId":"` + machineID + `","softwares":[]}`},
		{http.MethodPut, "/agent/api/operationSystems", `{"machineUniqueId":"` + machineID + `","operationSystem":{}}`},
		{http.MethodPut, "/agent/api/operationSystems/operationMode", `{"machineUniqueId":"` + machineID + `","operationSystemUniqueId":"` + machineID + `","operationMode":{}}`},
		{http.MethodPut, "/agent/api/users", `{"machineUniqueId":"` + machineID + `","user":{}}`},
		{http.MethodPut, "/agent/api/processes", `{"process":{}}`},
	}
	for _, item := range requests {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(item.method, item.path, strings.NewReader(item.body)))
		if response.Code != http.StatusOK {
			t.Errorf("%s %s returned HTTP %d: %s", item.method, item.path, response.Code, response.Body.String())
		}
	}
	for _, operation := range []string{"machine.get", "machine.activity", "software", "operatingSystem", "operationMode", "user", "process"} {
		if backend.called[operation] != 1 {
			t.Errorf("%s called %d times", operation, backend.called[operation])
		}
	}
}

func TestEnrollmentStartRoute(t *testing.T) {
	backend := &fakeBackend{}
	handler := New(backend)
	body := `{"enrollmentCode":"test-code","machineUniqueId":"11111111-1111-4111-8111-111111111111","publicKey":"base64-public-key"}`
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/agent/api/enrollment/start?api-version=1.0", strings.NewReader(body)))
	if response.Code != http.StatusOK || backend.called["enrollment.start"] != 1 {
		t.Fatalf("enrollment start = %d %q", response.Code, response.Body.String())
	}
}

func TestStrictSignedRouteRequiresHeaders(t *testing.T) {
	backend := &fakeBackend{}
	handler := NewWithEnrollment(backend, true)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPut, "/agent/api/machines?api-version=1.0", strings.NewReader(`{"machine":{"companyUniqueId":"22222222-2222-4222-8222-222222222222","networkAdapters":[]}}`)))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned strict request = %d", response.Code)
	}
}

func TestStrictSignedRouteAcceptsVerifiedRequest(t *testing.T) {
	backend := &fakeBackend{}
	handler := NewWithEnrollment(backend, true)
	request := httptest.NewRequest(http.MethodPut, "/agent/api/machines?api-version=1.0", strings.NewReader(`{"machine":{"companyUniqueId":"22222222-2222-4222-8222-222222222222","networkAdapters":[]}}`))
	request.Header.Set("X-Agent-Device-ID", "11111111-1111-4111-8111-111111111111")
	request.Header.Set("X-Agent-Credential", "test-credential")
	request.Header.Set("X-Agent-Timestamp", fmt.Sprintf("%d", time.Now().Unix()))
	request.Header.Set("X-Agent-Nonce", "test-nonce")
	request.Header.Set("X-Agent-Signature", "test-signature")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || backend.called["machine.put"] != 1 || backend.called["agent.verify"] != 1 {
		t.Fatalf("verified strict request = %d %q", response.Code, response.Body.String())
	}
}

func TestRejectsUnsupportedAPIVersion(t *testing.T) {
	backend := &fakeBackend{}
	handler := New(backend)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/agent/api/machines/11111111-1111-4111-8111-111111111111?api-version=2.0", nil))
	if response.Code != http.StatusBadRequest || backend.called["machine.get"] != 0 {
		t.Fatalf("unsupported version response = %d, backend calls = %d", response.Code, backend.called["machine.get"])
	}
}

func TestStrictMachineMismatchReturnsApplicationEnvelope(t *testing.T) {
	backend := &fakeBackend{}
	handler := NewWithEnrollment(backend, true)
	request := httptest.NewRequest(http.MethodGet, "/agent/api/machines/33333333-3333-4333-8333-333333333333", nil)
	request.Header.Set("X-Agent-Device-ID", "11111111-1111-4111-8111-111111111111")
	request.Header.Set("X-Agent-Credential", "test-credential")
	request.Header.Set("X-Agent-Timestamp", fmt.Sprintf("%d", time.Now().Unix()))
	request.Header.Set("X-Agent-Nonce", "test-nonce")
	request.Header.Set("X-Agent-Signature", "test-signature")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("mismatched machine response status = %d", response.Code)
	}
	if !strings.Contains(response.Body.String(), `"code":2`) || backend.called["machine.get"] != 0 {
		t.Fatalf("mismatched machine response = %q, backend calls = %d", response.Body.String(), backend.called["machine.get"])
	}
}

func TestRejectsInvalidJSONAndGUID(t *testing.T) {
	backend := &fakeBackend{}
	handler := New(backend)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPut, "/agent/api/machines", strings.NewReader(`{"machine":`)))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("invalid JSON returned HTTP %d", response.Code)
	}

	response = httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/agent/api/machines/not-a-guid", nil))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("invalid GUID returned HTTP %d", response.Code)
	}
}

func TestEnrollmentAndAuthenticationOperationalErrors(t *testing.T) {
	backend := &fakeBackend{}
	handler := NewWithEnrollment(backend, true)

	backend.enrollmentErr = ErrEnrollmentInvalid
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/agent/api/enrollment/start", strings.NewReader(`{"enrollmentCode":"bad","publicKey":"base64-public-key"}`)))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("invalid enrollment returned HTTP %d", response.Code)
	}

	backend.enrollmentErr = errors.New("database unavailable")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/agent/api/enrollment/start", strings.NewReader(`{"enrollmentCode":"bad","publicKey":"base64-public-key"}`)))
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("enrollment database failure returned HTTP %d", response.Code)
	}

	backend.verifyErr = ErrAgentAuthentication
	request := httptest.NewRequest(http.MethodPut, "/agent/api/machines", strings.NewReader(`{"machine":{"companyUniqueId":"22222222-2222-4222-8222-222222222222","networkAdapters":[]}}`))
	request.Header.Set("X-Agent-Device-ID", "11111111-1111-4111-8111-111111111111")
	request.Header.Set("X-Agent-Credential", "test-credential")
	request.Header.Set("X-Agent-Timestamp", fmt.Sprintf("%d", time.Now().Unix()))
	request.Header.Set("X-Agent-Nonce", "test-nonce")
	request.Header.Set("X-Agent-Signature", "test-signature")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("invalid agent credential returned HTTP %d", response.Code)
	}

	backend.verifyErr = errors.New("database unavailable")
	request = httptest.NewRequest(http.MethodPut, "/agent/api/machines", strings.NewReader(`{"machine":{"companyUniqueId":"22222222-2222-4222-8222-222222222222","networkAdapters":[]}}`))
	request.Header.Set("X-Agent-Device-ID", "11111111-1111-4111-8111-111111111111")
	request.Header.Set("X-Agent-Credential", "test-credential")
	request.Header.Set("X-Agent-Timestamp", fmt.Sprintf("%d", time.Now().Unix()))
	request.Header.Set("X-Agent-Nonce", "test-nonce")
	request.Header.Set("X-Agent-Signature", "test-signature")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("authentication database failure returned HTTP %d", response.Code)
	}
}

func TestMutationOperationalErrorReturns500(t *testing.T) {
	backend := &fakeBackend{mutationErr: errors.New("database unavailable")}
	handler := New(backend)
	body := `{"machine":{"companyUniqueId":"22222222-2222-4222-8222-222222222222","networkAdapters":[]}}`
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPut, "/agent/api/machines", strings.NewReader(body)))
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("mutation database failure returned HTTP %d", response.Code)
	}
}

func TestStrictRouteRejectsOversizedBodyBeforeAuthentication(t *testing.T) {
	backend := &fakeBackend{}
	handler := NewWithEnrollment(backend, true)
	request := httptest.NewRequest(http.MethodPut, "/agent/api/machines", strings.NewReader(strings.Repeat(" ", int(maxRequestBodyBytes+1))))
	request.Header.Set("X-Agent-Device-ID", "11111111-1111-4111-8111-111111111111")
	request.Header.Set("X-Agent-Credential", "unverified")
	request.Header.Set("X-Agent-Timestamp", fmt.Sprintf("%d", time.Now().Unix()))
	request.Header.Set("X-Agent-Nonce", "test-nonce")
	request.Header.Set("X-Agent-Signature", "test-signature")

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusRequestEntityTooLarge || backend.called["agent.verify"] != 0 {
		t.Fatalf("oversized body returned HTTP %d, verification calls = %d", response.Code, backend.called["agent.verify"])
	}
}
