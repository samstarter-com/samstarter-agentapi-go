package httpapi

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrEnrollmentInvalid   = errors.New("invalid or expired enrollment code")
	ErrAgentAuthentication = errors.New("agent credential or signature is invalid")
)

type EnrollmentStartRequest struct {
	EnrollmentCode  string    `json:"enrollmentCode"`
	MachineUniqueID uuid.UUID `json:"machineUniqueId"`
	MachineName     string    `json:"machineName"`
	PublicKey       string    `json:"publicKey"`
}

type EnrollmentStartResponse struct {
	Response
	CompanyUniqueID     uuid.UUID `json:"companyUniqueId"`
	MachineUniqueID     uuid.UUID `json:"machineUniqueId"`
	Credential          string    `json:"credential"`
	CredentialExpiresAt time.Time `json:"credentialExpiresAt"`
}

type AgentAuth struct {
	CompanyUniqueID uuid.UUID
	MachineUniqueID uuid.UUID
}

type Response struct {
	Code     int       `json:"code"`
	Message  *string   `json:"message"`
	UniqueID uuid.UUID `json:"uniqueId"`
}

type MachineRequest struct {
	Machine Machine `json:"machine"`
}

type Machine struct {
	CompanyUniqueID           uuid.UUID        `json:"companyUniqueId"`
	UniqueID                  uuid.UUID        `json:"uniqueId"`
	Name                      string           `json:"name"`
	MonitorCount              int              `json:"monitorCount"`
	MonitorsSameDisplayFormat bool             `json:"monitorsSameDisplayFormat"`
	MouseButtons              int              `json:"mouseButtons"`
	ScreenOrientation         string           `json:"screenOrientation"`
	ProcessorCount            int              `json:"processorCount"`
	MemoryTotalCapacity       float64          `json:"memoryTotalCapacity"`
	Processor                 Processor        `json:"processor"`
	NetworkAdapters           []NetworkAdapter `json:"networkAdapters"`
}

type Processor struct {
	Is64BitProcess    bool         `json:"is64BitProcess"`
	Manufacturer      Manufacturer `json:"manufacturer"`
	ProcessorID       string       `json:"processorId"`
	DeviceID          string       `json:"deviceID"`
	SocketDesignation string       `json:"socketDesignation"`
}

type Manufacturer struct {
	Name string `json:"name"`
}

type NetworkAdapter struct {
	Caption   string `json:"caption"`
	MacAdress string `json:"macAdress"`
}

type SoftwareRequest struct {
	Softwares       []SoftwareChange `json:"softwares"`
	MachineUniqueID uuid.UUID        `json:"machineUniqueId"`
}

type SoftwareChange struct {
	Software Software `json:"software"`
	Status   int      `json:"status"`
}

type Software struct {
	Name             string     `json:"name"`
	Publisher        *Publisher `json:"publisher"`
	InstallDate      string     `json:"installDate"`
	Version          string     `json:"version"`
	SystemComponent  string     `json:"systemComponent"`
	WindowsInstaller string     `json:"windowsInstaller"`
	ReleaseType      string     `json:"releaseType"`
}

type Publisher struct {
	Name string `json:"name"`
}

type OperationSystemRequest struct {
	OperationSystem OperationSystem `json:"operationSystem"`
	MachineUniqueID uuid.UUID       `json:"machineUniqueId"`
}

type OperationSystem struct {
	Name                 string    `json:"name"`
	Version              string    `json:"version"`
	MaxNumberOfProcesses uint32    `json:"maxNumberOfProcesses"`
	MaxProcessMemorySize uint64    `json:"maxProcessMemorySize"`
	Architecture         string    `json:"architecture"`
	BuildNumber          string    `json:"buildNumber"`
	UniqueID             uuid.UUID `json:"uniqueId"`
}

type OperationModeRequest struct {
	OperationMode           OperationMode `json:"operationMode"`
	MachineUniqueID         uuid.UUID     `json:"machineUniqueId"`
	OperationSystemUniqueID uuid.UUID     `json:"operationSystemUniqueId"`
}

type OperationMode struct {
	BootMode             string `json:"bootMode"`
	EnvironmentVariables string `json:"environmentVariables"`
	LogicalDrives        string `json:"logicalDrives"`
	Secure               bool   `json:"secure"`
	SerialNumber         string `json:"serialNumber"`
	SystemDirectory      string `json:"systemDirectory"`
}

type UserRequest struct {
	User            User      `json:"user"`
	MachineUniqueID uuid.UUID `json:"machineUniqueId"`
}

type User struct {
	UserDomainName string `json:"userDomainName"`
	UserName       string `json:"userName"`
	IsEmpty        bool   `json:"isEmpty"`
}

type ProcessRequest struct {
	Process Process `json:"process"`
}

type Process struct {
	Name                      string    `json:"name"`
	DateTime                  time.Time `json:"dateTime"`
	Status                    int       `json:"status"`
	MachineObservableUniqueID uuid.UUID `json:"machineObservableUniqueId"`
}

type ObservedProcess struct {
	ID          uuid.UUID `json:"id"`
	ProcessName string    `json:"processName"`
}

type AgentData struct {
	Interval int `json:"interval"`
}

type DataResponse struct {
	Response
	ObservedProcesses []ObservedProcess `json:"observedProcesses"`
	AgentData         *AgentData        `json:"agentData"`
}
