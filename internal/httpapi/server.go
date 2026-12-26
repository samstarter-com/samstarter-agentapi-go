package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const maxRequestBodyBytes int64 = 4 << 20

type Backend interface {
	Ready(context.Context) error
	StartEnrollment(context.Context, EnrollmentStartRequest) (EnrollmentStartResponse, error)
	VerifyAgentRequest(context.Context, string, string, string, string, string, string, string, string) (AgentAuth, error)
	CheckCompany(context.Context, uuid.UUID) (int, error)
	AddMachine(context.Context, MachineRequest) (Response, error)
	GetMachineData(context.Context, uuid.UUID) (DataResponse, error)
	SetMachineActivity(context.Context, uuid.UUID) (Response, error)
	SetSoftware(context.Context, SoftwareRequest) (Response, error)
	SetOperationSystem(context.Context, OperationSystemRequest) (Response, error)
	SetOperationMode(context.Context, OperationModeRequest) (Response, error)
	SetUser(context.Context, UserRequest) (Response, error)
	SetProcess(context.Context, ProcessRequest) (Response, error)
}

type Server struct {
	backend           Backend
	mux               *http.ServeMux
	requireEnrollment bool
}

func New(backend Backend) http.Handler {
	return NewWithEnrollment(backend, false)
}

func NewWithEnrollment(backend Backend, requireEnrollment bool) http.Handler {
	server := &Server{backend: backend, mux: http.NewServeMux(), requireEnrollment: requireEnrollment}
	server.routes()
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.HasPrefix(request.URL.Path, "/agent/api/") && !validAPIVersion(request) {
			writeJSON(writer, http.StatusBadRequest, map[string]string{"error": "unsupported API version"})
			return
		}
		server.mux.ServeHTTP(writer, request)
	})
}

func (server *Server) routes() {
	server.mux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, _ *http.Request) {
		writeText(writer, http.StatusOK, "Healthy")
	})
	server.mux.HandleFunc("GET /livez", func(writer http.ResponseWriter, _ *http.Request) {
		writeText(writer, http.StatusOK, "Alive")
	})
	server.mux.HandleFunc("GET /readyz", func(writer http.ResponseWriter, request *http.Request) {
		if err := server.backend.Ready(request.Context()); err != nil {
			writeText(writer, http.StatusServiceUnavailable, "Not Ready")
			return
		}
		writeText(writer, http.StatusOK, "Ready")
	})

	server.mux.HandleFunc("POST /agent/api/enrollment/start", server.startEnrollment)
	server.mux.HandleFunc("GET /agent/api/companies/check/{uniqueCompanyId}", server.authorizeCompanyCheck(server.checkCompany))
	server.mux.HandleFunc("PUT /agent/api/machines", server.authorize(server.addMachine))
	server.mux.HandleFunc("GET /agent/api/machines/{machineId}", server.authorize(server.getMachineData))
	server.mux.HandleFunc("POST /agent/api/machines/activity/{machineId}", server.authorize(server.setMachineActivity))
	server.mux.HandleFunc("PUT /agent/api/softwares", server.authorize(server.setSoftware))
	server.mux.HandleFunc("PUT /agent/api/operationSystems", server.authorize(server.setOperationSystem))
	server.mux.HandleFunc("PUT /agent/api/operationSystems/operationMode", server.authorize(server.setOperationMode))
	server.mux.HandleFunc("PUT /agent/api/users", server.authorize(server.setUser))
	server.mux.HandleFunc("PUT /agent/api/processes", server.authorize(server.setProcess))
}

type agentAuthContextKeyType struct{}

var agentAuthContextKey agentAuthContextKeyType

func AgentAuthFromContext(ctx context.Context) (AgentAuth, bool) {
	auth, ok := ctx.Value(agentAuthContextKey).(AgentAuth)
	return auth, ok
}

func (server *Server) startEnrollment(writer http.ResponseWriter, request *http.Request) {
	var payload EnrollmentStartRequest
	if !decodeJSON(writer, request, &payload) {
		return
	}
	result, err := server.backend.StartEnrollment(request.Context(), payload)
	if err != nil {
		if errors.Is(err, ErrEnrollmentInvalid) {
			writeJSON(writer, http.StatusUnauthorized, EnrollmentStartResponse{Response: Response{Code: 1, Message: stringPointer("invalid or expired enrollment code")}})
			return
		}
		log.Printf("agent enrollment start failed: %v", err)
		writeJSON(writer, http.StatusInternalServerError, map[string]string{"error": "enrollment service unavailable"})
		return
	}
	writeJSON(writer, http.StatusOK, result)
}

func (server *Server) authorize(next http.HandlerFunc) http.HandlerFunc {
	return server.authorizeCompanyCheck(next)
}

func (server *Server) authorizeCompanyCheck(next http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if !server.requireEnrollment {
			next(writer, request)
			return
		}
		deviceID := request.Header.Get("X-Agent-Device-ID")
		credential := request.Header.Get("X-Agent-Credential")
		timestampText := request.Header.Get("X-Agent-Timestamp")
		nonce := request.Header.Get("X-Agent-Nonce")
		signature := request.Header.Get("X-Agent-Signature")
		if deviceID == "" || credential == "" || timestampText == "" || nonce == "" || signature == "" {
			writeJSON(writer, http.StatusUnauthorized, map[string]string{"error": "agent enrollment credential required"})
			return
		}
		timestamp, err := strconv.ParseInt(timestampText, 10, 64)
		if err != nil || timestamp < time.Now().Unix()-300 || timestamp > time.Now().Unix()+300 {
			writeJSON(writer, http.StatusUnauthorized, map[string]string{"error": "agent request timestamp is invalid or expired"})
			return
		}
		body := []byte{}
		if request.Body != nil {
			request.Body = http.MaxBytesReader(writer, request.Body, maxRequestBodyBytes)
			body, err = io.ReadAll(request.Body)
			if err != nil {
				writeRequestBodyError(writer, err)
				return
			}
			request.Body = io.NopCloser(bytes.NewReader(body))
		}
		digest := sha256.Sum256(body)
		bodyHash := hex.EncodeToString(digest[:])
		canonicalPath := request.URL.Path
		if request.URL.RawQuery != "" {
			canonicalPath += "?" + request.URL.RawQuery
		}
		auth, err := server.backend.VerifyAgentRequest(request.Context(), deviceID, credential, request.Method, canonicalPath, timestampText, nonce, bodyHash, signature)
		if err != nil {
			if errors.Is(err, ErrAgentAuthentication) {
				writeJSON(writer, http.StatusUnauthorized, map[string]string{"error": "agent credential or signature is invalid"})
				return
			}
			log.Printf("agent authentication service failed: %v", err)
			writeJSON(writer, http.StatusInternalServerError, map[string]string{"error": "agent authentication service unavailable"})
			return
		}
		ctx := context.WithValue(request.Context(), agentAuthContextKey, auth)
		next(writer, request.WithContext(ctx))
	}
}

func stringPointer(value string) *string {
	return &value
}

func (server *Server) checkCompany(writer http.ResponseWriter, request *http.Request) {
	companyID, ok := pathUUID(writer, request, "uniqueCompanyId")
	if !ok {
		return
	}
	result, err := server.backend.CheckCompany(request.Context(), companyID)
	if err != nil {
		writeJSON(writer, http.StatusInternalServerError, map[string]int{"code": 1})
		return
	}
	writeJSON(writer, http.StatusOK, result)
}

func (server *Server) addMachine(writer http.ResponseWriter, request *http.Request) {
	var payload MachineRequest
	if !decodeJSON(writer, request, &payload) {
		return
	}
	result, err := server.backend.AddMachine(request.Context(), payload)
	server.writeResponse(writer, request, result, err)
}

func (server *Server) getMachineData(writer http.ResponseWriter, request *http.Request) {
	machineID, ok := pathUUID(writer, request, "machineId")
	if !ok {
		return
	}
	if auth, ok := AgentAuthFromContext(request.Context()); ok && auth.MachineUniqueID != machineID {
		writeJSON(writer, http.StatusOK, DataResponse{
			Response:          Response{Code: 2, Message: stringPointer("agent is not authorized for this machine")},
			ObservedProcesses: []ObservedProcess{},
		})
		return
	}
	result, err := server.backend.GetMachineData(request.Context(), machineID)
	if err != nil {
		writeJSON(writer, http.StatusInternalServerError, DataResponse{Response: Response{Code: 1}, ObservedProcesses: []ObservedProcess{}})
		return
	}
	writeJSON(writer, http.StatusOK, result)
}

func (server *Server) setMachineActivity(writer http.ResponseWriter, request *http.Request) {
	machineID, ok := pathUUID(writer, request, "machineId")
	if !ok {
		return
	}
	result, err := server.backend.SetMachineActivity(request.Context(), machineID)
	server.writeResponse(writer, request, result, err)
}

func (server *Server) setSoftware(writer http.ResponseWriter, request *http.Request) {
	var payload SoftwareRequest
	if !decodeJSON(writer, request, &payload) {
		return
	}
	result, err := server.backend.SetSoftware(request.Context(), payload)
	server.writeResponse(writer, request, result, err)
}

func (server *Server) setOperationSystem(writer http.ResponseWriter, request *http.Request) {
	var payload OperationSystemRequest
	if !decodeJSON(writer, request, &payload) {
		return
	}
	result, err := server.backend.SetOperationSystem(request.Context(), payload)
	server.writeResponse(writer, request, result, err)
}

func (server *Server) setOperationMode(writer http.ResponseWriter, request *http.Request) {
	var payload OperationModeRequest
	if !decodeJSON(writer, request, &payload) {
		return
	}
	result, err := server.backend.SetOperationMode(request.Context(), payload)
	server.writeResponse(writer, request, result, err)
}

func (server *Server) setUser(writer http.ResponseWriter, request *http.Request) {
	var payload UserRequest
	if !decodeJSON(writer, request, &payload) {
		return
	}
	result, err := server.backend.SetUser(request.Context(), payload)
	server.writeResponse(writer, request, result, err)
}

func (server *Server) setProcess(writer http.ResponseWriter, request *http.Request) {
	var payload ProcessRequest
	if !decodeJSON(writer, request, &payload) {
		return
	}
	result, err := server.backend.SetProcess(request.Context(), payload)
	server.writeResponse(writer, request, result, err)
}

func (server *Server) writeResponse(writer http.ResponseWriter, request *http.Request, result Response, err error) {
	if err != nil {
		log.Printf("agent API %s %s failed: %v", request.Method, request.URL.Path, err)
		writeJSON(writer, http.StatusInternalServerError, Response{Code: 1, Message: stringPointer("agent API operation failed")})
		return
	}
	writeJSON(writer, http.StatusOK, result)
}

func decodeJSON(writer http.ResponseWriter, request *http.Request, destination any) bool {
	request.Body = http.MaxBytesReader(writer, request.Body, maxRequestBodyBytes)
	decoder := json.NewDecoder(request.Body)
	if err := decoder.Decode(destination); err != nil {
		writeRequestBodyError(writer, err)
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			writeRequestBodyError(writer, err)
		} else {
			writeJSON(writer, http.StatusBadRequest, map[string]string{"error": "request body must contain one JSON value"})
		}
		return false
	}
	return true
}

func writeRequestBodyError(writer http.ResponseWriter, err error) {
	var maxBytesError *http.MaxBytesError
	if errors.As(err, &maxBytesError) {
		writeJSON(writer, http.StatusRequestEntityTooLarge, map[string]string{"error": "request body exceeds the maximum size"})
		return
	}
	writeJSON(writer, http.StatusBadRequest, map[string]string{"error": "invalid or unreadable request body"})
}

func pathUUID(writer http.ResponseWriter, request *http.Request, parameter string) (uuid.UUID, bool) {
	value, err := uuid.Parse(request.PathValue(parameter))
	if err != nil {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"error": "route value must be a GUID"})
		return uuid.Nil, false
	}
	return value, true
}

func writeText(writer http.ResponseWriter, status int, body string) {
	writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	writer.WriteHeader(status)
	_, _ = io.WriteString(writer, body)
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}

func validAPIVersion(request *http.Request) bool {
	version := request.URL.Query().Get("api-version")
	if version == "" {
		version = request.Header.Get("api-version")
	}
	return version == "" || strings.TrimSpace(version) == "1.0"
}
