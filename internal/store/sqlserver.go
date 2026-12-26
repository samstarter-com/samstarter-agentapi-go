package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"samstarter-agentapi-go/internal/httpapi"

	"github.com/google/uuid"
	_ "github.com/microsoft/go-mssqldb"
)

type SQLServer struct {
	db *sql.DB
}

func Open(connectionString string) (*SQLServer, error) {
	dsn, err := normalizeConnectionString(connectionString)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlserver", dsn)
	if err != nil {
		return nil, fmt.Errorf("open SQL Server connection: %w", err)
	}
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(5)
	db.SetConnMaxIdleTime(5 * time.Minute)
	return &SQLServer{db: db}, nil
}

func (store *SQLServer) Close() error {
	return store.db.Close()
}

func (store *SQLServer) Ready(ctx context.Context) error {
	pingContext, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return store.db.PingContext(pingContext)
}

func normalizeConnectionString(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("SQL Server connection string is required")
	}
	if strings.Contains(raw, "://") {
		return raw, nil
	}

	values := make(map[string]string)
	for _, part := range strings.Split(raw, ";") {
		key, value, found := strings.Cut(part, "=")
		if found {
			values[strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(value)
		}
	}
	server := firstValue(values, "server", "data source", "address", "addr")
	if server == "" {
		return "", errors.New("SQL Server connection string has no server")
	}
	port := "1433"
	if comma := strings.LastIndex(server, ","); comma >= 0 {
		port = strings.TrimSpace(server[comma+1:])
		server = strings.TrimSpace(server[:comma])
		if _, err := strconv.Atoi(port); err != nil {
			return "", errors.New("SQL Server port is invalid")
		}
	}
	if strings.Contains(server, "\\") {
		return "", errors.New("SQL Server named instances are unsupported; configure a TCP host and port")
	}
	username := firstValue(values, "user id", "uid", "user", "userid")
	password := firstValue(values, "password", "pwd")
	databaseName := firstValue(values, "database", "initial catalog")
	if username == "" || databaseName == "" {
		return "", errors.New("SQL Server connection string must include a user and database")
	}
	query := url.Values{}
	query.Set("database", databaseName)
	if strings.EqualFold(firstValue(values, "trustservercertificate", "trust server certificate"), "true") {
		query.Set("encrypt", "true")
		query.Set("TrustServerCertificate", "true")
	} else if encryption := firstValue(values, "encrypt"); encryption != "" {
		query.Set("encrypt", strings.ToLower(encryption))
	} else {
		query.Set("encrypt", "disable")
	}
	if timeout := firstValue(values, "connection timeout", "connect timeout"); timeout != "" {
		query.Set("connection timeout", timeout)
	}
	return "sqlserver://" + url.UserPassword(username, password).String() + "@" + server + ":" + port + "?" + query.Encode(), nil
}

func firstValue(values map[string]string, keys ...string) string {
	for _, key := range keys {
		if value := values[key]; value != "" {
			return value
		}
	}
	return ""
}

func response(code int, message string, id uuid.UUID) httpapi.Response {
	var messagePointer *string
	if message != "" {
		messagePointer = &message
	}
	return httpapi.Response{Code: code, Message: messagePointer, UniqueID: id}
}

func responseError(code int, message string) (httpapi.Response, error) {
	return response(code, message, uuid.Nil), nil
}

func (store *SQLServer) CheckCompany(ctx context.Context, companyID uuid.UUID) (int, error) {
	if auth, ok := httpapi.AgentAuthFromContext(ctx); ok && auth.CompanyUniqueID != companyID {
		return 1, nil
	}
	var machineLimit, machineCount int
	err := store.db.QueryRowContext(ctx, `
SELECT ISNULL(a.MachineCount, 0), COUNT(m.Id)
FROM dbo.StructureUnits AS su
LEFT JOIN dbo.Accounts AS a ON a.Id = su.AccountId
LEFT JOIN dbo.Machines AS m ON m.CompanyId = su.Id
WHERE su.UnitType = 0 AND su.UniqueId = @p1
GROUP BY a.MachineCount`, companyID).Scan(&machineLimit, &machineCount)
	if errors.Is(err, sql.ErrNoRows) {
		return 1, nil
	}
	if err != nil {
		return 1, err
	}
	if machineLimit <= machineCount {
		return 22, nil
	}
	return 0, nil
}

func (store *SQLServer) AddMachine(ctx context.Context, request httpapi.MachineRequest) (httpapi.Response, error) {
	machine := request.Machine
	if machine.NetworkAdapters == nil {
		return responseError(19, "machine networkAdapters is required")
	}
	companyID := machine.CompanyUniqueID
	if companyID == uuid.Nil {
		return responseError(2, "company unique id is required")
	}

	authenticated := false
	authMachineID := uuid.Nil
	if auth, ok := httpapi.AgentAuthFromContext(ctx); ok {
		authenticated = true
		authMachineID = auth.MachineUniqueID
		if auth.CompanyUniqueID != companyID {
			return responseError(2, "agent is not authorized for this company")
		}
		if machine.UniqueID != uuid.Nil && machine.UniqueID != auth.MachineUniqueID {
			return responseError(2, "agent is not authorized for this machine")
		}
		if machine.UniqueID == uuid.Nil {
			machine.UniqueID = auth.MachineUniqueID
			request.Machine = machine
		}
	}
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return response(1, "database operation failed", uuid.Nil), err
	}
	defer tx.Rollback()

	var companyPK, machineLimit, machineCount int
	err = tx.QueryRowContext(ctx, `
SELECT su.Id, ISNULL(a.MachineCount, 0), COUNT(m.Id)
FROM dbo.StructureUnits AS su WITH (UPDLOCK, HOLDLOCK)
LEFT JOIN dbo.Accounts AS a ON a.Id = su.AccountId
LEFT JOIN dbo.Machines AS m ON m.CompanyId = su.Id
WHERE su.UnitType = 0 AND su.UniqueId = @p1
GROUP BY su.Id, a.MachineCount`, companyID).Scan(&companyPK, &machineLimit, &machineCount)
	if errors.Is(err, sql.ErrNoRows) {
		return responseError(2, "company does not exist")
	}
	if err != nil {
		return response(2, "company lookup failed", uuid.Nil), fmt.Errorf("lookup company for machine registration: %w", err)
	}

	machineID := machine.UniqueID
	var machinePK int
	var existingCompanyPK int
	var existingProcessorID sql.NullInt64
	var disabled bool
	machineIsNew := machineID == uuid.Nil
	if machineID != uuid.Nil {
		err = tx.QueryRowContext(ctx, `SELECT Id, IsDisabled, CompanyId, ProcessorId FROM dbo.Machines WITH (UPDLOCK, HOLDLOCK) WHERE UniqueId=@p1`, machineID).Scan(&machinePK, &disabled, &existingCompanyPK, &existingProcessorID)
		if errors.Is(err, sql.ErrNoRows) {
			var deleted bool
			checkErr := tx.QueryRowContext(ctx, `SELECT CASE WHEN EXISTS (SELECT 1 FROM dbo.DeletedMachines WHERE UniqueId=@p1) THEN 1 ELSE 0 END`, machineID).Scan(&deleted)
			if checkErr != nil {
				return response(1, "machine status lookup failed", machineID), checkErr
			}
			if deleted {
				return response(20, "machine is deleted", machineID), nil
			}
			if authenticated && machineID == authMachineID {
				machineIsNew = true
			} else {
				return response(18, "machine does not exist", machineID), nil
			}
		} else if err != nil {
			return response(1, "machine status lookup failed", machineID), err
		} else {
			machineIsNew = false
			if !machineBelongsToCompany(existingCompanyPK, companyPK) {
				return response(2, "machine belongs to a different company", machineID), nil
			}
			if disabled {
				return response(21, "machine is disabled", machineID), nil
			}
		}
	}
	if machineIsNew && machineCount >= machineLimit {
		return responseError(22, "machine registration quota exceeded")
	}

	now := time.Now().UTC()
	var processorID int
	if machineIsNew {
		manufacturerID, err := ensureManufacturer(ctx, tx, machine.Processor.Manufacturer.Name)
		if err != nil {
			return response(1, "processor registration failed", uuid.Nil), fmt.Errorf("ensure processor manufacturer: %w", err)
		}
		processorID, err = insertProcessor(ctx, tx, machine.Processor, manufacturerID)
		if err != nil {
			return response(1, "processor registration failed", uuid.Nil), fmt.Errorf("insert processor: %w", err)
		}
		if machineID == uuid.Nil {
			machineID, err = uuid.NewRandom()
			if err != nil {
				return response(1, "machine registration failed", uuid.Nil), fmt.Errorf("generate machine id: %w", err)
			}
		}
		err = tx.QueryRowContext(ctx, `
INSERT INTO dbo.Machines
    (Name, MonitorCount, MonitorsSameDisplayFormat, MouseButtons, ScreenOrientation,
     ProcessorCount, MemoryTotalCapacity, UniqueId, CompanyId, CompanyUniqueId,
     CurrentLinkedStructureUnitId, LastActivityDateTime, IsDisabled, CreatedOn, ModifiedOn,
     CurrentUserId, CurrentDomainUserId, ProcessorId)
OUTPUT inserted.Id
VALUES (@p1,@p2,@p3,@p4,@p5,@p6,@p7,@p8,@p9,@p10,@p9,@p11,0,@p11,@p11,NULL,NULL,@p12)`,
			machine.Name, machine.MonitorCount, machine.MonitorsSameDisplayFormat, machine.MouseButtons,
			machine.ScreenOrientation, machine.ProcessorCount, machine.MemoryTotalCapacity,
			machineID, companyPK, companyID, now, processorID).Scan(&machinePK)
		if err != nil {
			return response(1, "machine registration failed", uuid.Nil), fmt.Errorf("insert machine: %w", err)
		}
	} else {
		processorID, err = updateOrInsertMachineProcessor(ctx, tx, machinePK, existingProcessorID, machine.Processor)
		if err != nil {
			return response(1, "processor registration failed", machineID), fmt.Errorf("update machine processor: %w", err)
		}
		_, err = tx.ExecContext(ctx, `
UPDATE dbo.Machines SET Name=@p1, MonitorCount=@p2, MonitorsSameDisplayFormat=@p3,
    MouseButtons=@p4, ScreenOrientation=@p5, ProcessorCount=@p6, MemoryTotalCapacity=@p7,
    CompanyId=@p8, CompanyUniqueId=@p9, LastActivityDateTime=@p10, ProcessorId=@p11, ModifiedOn=@p10
WHERE Id=@p12`, machine.Name, machine.MonitorCount, machine.MonitorsSameDisplayFormat,
			machine.MouseButtons, machine.ScreenOrientation, machine.ProcessorCount,
			machine.MemoryTotalCapacity, companyPK, companyID, now, processorID, machinePK)
		if err != nil {
			return response(1, "machine update failed", machineID), err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM dbo.NetworkAdapters WHERE MachineId=@p1`, machinePK); err != nil {
			return response(1, "machine network update failed", machineID), err
		}
		if err = insertNetworkAdapters(ctx, tx, machinePK, machine.NetworkAdapters); err != nil {
			return response(1, "machine network update failed", machineID), err
		}
		if err = tx.Commit(); err != nil {
			return response(1, "machine update failed", machineID), err
		}
		return response(0, "", machineID), nil
	}

	if err = insertNetworkAdapters(ctx, tx, machinePK, machine.NetworkAdapters); err != nil {
		return response(1, "machine network registration failed", uuid.Nil), fmt.Errorf("insert machine network adapters: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return response(1, "machine registration failed", uuid.Nil), fmt.Errorf("commit machine registration: %w", err)
	}
	return response(0, "", machineID), nil
}

func ensureManufacturer(ctx context.Context, tx *sql.Tx, name string) (int, error) {
	var manufacturerID int
	err := tx.QueryRowContext(ctx, `SELECT TOP (1) Id FROM dbo.Manufacturers WITH (UPDLOCK, HOLDLOCK) WHERE LOWER(Name)=LOWER(@p1)`, name).Scan(&manufacturerID)
	if err == nil {
		return manufacturerID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO dbo.Manufacturers (Name) OUTPUT inserted.Id VALUES (@p1)`, name).Scan(&manufacturerID)
	return manufacturerID, err
}

func insertProcessor(ctx context.Context, tx *sql.Tx, processor httpapi.Processor, manufacturerID int) (int, error) {
	var processorID int
	err := tx.QueryRowContext(ctx, `
INSERT INTO dbo.Processors (ProcessorId, DeviceID, SocketDesignation, Is64BitProcess, ManufacturerId)
OUTPUT inserted.Id VALUES (@p1,@p2,@p3,@p4,@p5)`, processor.ProcessorID, processor.DeviceID,
		processor.SocketDesignation, processor.Is64BitProcess, manufacturerID).Scan(&processorID)
	return processorID, err
}

func updateOrInsertMachineProcessor(ctx context.Context, tx *sql.Tx, machineID int, currentProcessorID sql.NullInt64, processor httpapi.Processor) (int, error) {
	manufacturerID, err := ensureManufacturer(ctx, tx, processor.Manufacturer.Name)
	if err != nil {
		return 0, err
	}
	if currentProcessorID.Valid {
		result, err := tx.ExecContext(ctx, `
UPDATE dbo.Processors
SET ProcessorId=@p1, DeviceID=@p2, SocketDesignation=@p3, Is64BitProcess=@p4, ManufacturerId=@p5
WHERE Id=@p6
  AND NOT EXISTS (SELECT 1 FROM dbo.Machines WHERE ProcessorId=@p6 AND Id<>@p7)`,
			processor.ProcessorID, processor.DeviceID, processor.SocketDesignation,
			processor.Is64BitProcess, manufacturerID, currentProcessorID.Int64, machineID)
		if err != nil {
			return 0, err
		}
		updated, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		if updated > 0 {
			return int(currentProcessorID.Int64), nil
		}
	}
	return insertProcessor(ctx, tx, processor, manufacturerID)
}

func insertNetworkAdapters(ctx context.Context, tx *sql.Tx, machineID int, adapters []httpapi.NetworkAdapter) error {
	for _, adapter := range adapters {
		if _, err := tx.ExecContext(ctx, `INSERT INTO dbo.NetworkAdapters (MachineId, Caption, MacAdress) VALUES (@p1,@p2,@p3)`, machineID, adapter.Caption, adapter.MacAdress); err != nil {
			return err
		}
	}
	return nil
}

func machineBelongsToCompany(existingCompanyPK, requestedCompanyPK int) bool {
	return existingCompanyPK == requestedCompanyPK
}

func (store *SQLServer) GetMachineData(ctx context.Context, machineID uuid.UUID) (httpapi.DataResponse, error) {
	if err := store.verifyAgentMachineContext(ctx, machineID); err != nil {
		if errors.Is(err, errAgentMachineUnauthorized) || errors.Is(err, errAgentCompanyUnauthorized) {
			return httpapi.DataResponse{
				Response:          response(2, err.Error(), uuid.Nil),
				ObservedProcesses: []httpapi.ObservedProcess{},
			}, nil
		}
		return httpapi.DataResponse{ObservedProcesses: []httpapi.ObservedProcess{}}, err
	}
	result := httpapi.DataResponse{ObservedProcesses: []httpapi.ObservedProcess{}}
	var interval int
	err := store.db.QueryRowContext(ctx, `
SELECT a.DefaultAgentInterval FROM dbo.Machines AS m
JOIN dbo.StructureUnits AS su ON su.Id=m.CompanyId
JOIN dbo.Accounts AS a ON a.Id=su.AccountId
WHERE m.UniqueId=@p1`, machineID).Scan(&interval)
	if errors.Is(err, sql.ErrNoRows) {
		result.Response = response(1, "machine does not exist", uuid.Nil)
		return result, nil
	}
	if err != nil {
		return result, err
	}
	rows, err := store.db.QueryContext(ctx, `
SELECT CONVERT(varchar(36), mop.UniqueId), o.ProcessName
FROM dbo.MachineObservedProcesses AS mop
JOIN dbo.Observables AS o ON o.Id=mop.ObservableId
WHERE mop.MachineId=(SELECT Id FROM dbo.Machines WHERE UniqueId=@p1)`, machineID)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var item httpapi.ObservedProcess
		var id string
		if err := rows.Scan(&id, &item.ProcessName); err != nil {
			return result, err
		}
		item.ID, err = uuid.Parse(strings.TrimSpace(id))
		if err != nil {
			return result, fmt.Errorf("parse observed process id: %w", err)
		}
		result.ObservedProcesses = append(result.ObservedProcesses, item)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	result.Response = response(0, "", uuid.Nil)
	result.AgentData = &httpapi.AgentData{Interval: interval}
	return result, nil
}

func (store *SQLServer) SetMachineActivity(ctx context.Context, machineID uuid.UUID) (httpapi.Response, error) {
	if err := store.verifyAgentMachineContext(ctx, machineID); err != nil {
		if errors.Is(err, errAgentMachineUnauthorized) || errors.Is(err, errAgentCompanyUnauthorized) {
			return responseError(2, err.Error())
		}
		return response(1, "database operation failed", machineID), err
	}
	return store.updateMachineActivity(ctx, machineID)
}

func (store *SQLServer) updateMachineActivity(ctx context.Context, machineID uuid.UUID) (httpapi.Response, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return response(1, "database operation failed", machineID), err
	}
	defer tx.Rollback()
	var id int
	var disabled bool
	err = tx.QueryRowContext(ctx, `SELECT Id, IsDisabled FROM dbo.Machines WHERE UniqueId=@p1`, machineID).Scan(&id, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		var deleted bool
		if checkErr := tx.QueryRowContext(ctx, `SELECT CASE WHEN EXISTS (SELECT 1 FROM dbo.DeletedMachines WHERE UniqueId=@p1) THEN 1 ELSE 0 END`, machineID).Scan(&deleted); checkErr != nil {
			return response(1, "machine status lookup failed", machineID), checkErr
		}
		if deleted {
			return response(20, "machine is deleted", machineID), nil
		}
		return response(18, "machine does not exist", machineID), nil
	}
	if err != nil {
		return response(1, "machine status lookup failed", machineID), err
	}
	if disabled {
		return response(21, "machine is disabled", machineID), nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE dbo.Machines SET LastActivityDateTime=@p1, ModifiedOn=@p1 WHERE Id=@p2`, time.Now().UTC(), id); err != nil {
		return response(1, "activity update failed", machineID), err
	}
	if err := tx.Commit(); err != nil {
		return response(1, "activity update failed", machineID), err
	}
	return response(0, "", machineID), nil
}
