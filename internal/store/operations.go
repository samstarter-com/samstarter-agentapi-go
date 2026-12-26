package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"samstarter-agentapi-go/internal/httpapi"

	"github.com/google/uuid"
)

func (store *SQLServer) SetOperationSystem(ctx context.Context, request httpapi.OperationSystemRequest) (httpapi.Response, error) {
	if err := store.verifyAgentMachineContext(ctx, request.MachineUniqueID); err != nil {
		if errors.Is(err, errAgentMachineUnauthorized) || errors.Is(err, errAgentCompanyUnauthorized) {
			return responseError(2, err.Error())
		}
		return response(6, "database operation failed", uuid.Nil), err
	}
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return response(6, "database operation failed", uuid.Nil), err
	}
	defer tx.Rollback()
	var machineID int
	if err := tx.QueryRowContext(ctx, `SELECT Id FROM dbo.Machines WHERE UniqueId=@p1`, request.MachineUniqueID).Scan(&machineID); errors.Is(err, sql.ErrNoRows) {
		return responseError(6, "machine does not exist")
	} else if err != nil {
		return response(6, "machine lookup failed", uuid.Nil), err
	}

	osInfo := request.OperationSystem
	var uniqueIDText string
	err = tx.QueryRowContext(ctx, `
SELECT TOP (1) CONVERT(varchar(36), UniqueId) FROM dbo.OperationSystems WITH (UPDLOCK, HOLDLOCK)
WHERE Name=@p1 AND Version=@p2 AND MaxNumberOfProcesses=@p3 AND MaxProcessMemorySize=@p4
  AND Architecture=@p5 AND BuildNumber=@p6`, osInfo.Name, osInfo.Version,
		osInfo.MaxNumberOfProcesses, osInfo.MaxProcessMemorySize, osInfo.Architecture, osInfo.BuildNumber).Scan(&uniqueIDText)
	if err == nil {
		uniqueID, parseErr := uuid.Parse(uniqueIDText)
		if parseErr != nil {
			return response(7, "operating system ID is invalid", uuid.Nil), parseErr
		}
		if commitErr := tx.Commit(); commitErr != nil {
			return response(7, "operating system lookup failed", uuid.Nil), commitErr
		}
		return response(0, "", uniqueID), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return response(7, "operating system lookup failed", uuid.Nil), err
	}
	uniqueID, err := uuid.NewRandom()
	if err != nil {
		return response(7, "operating system registration failed", uuid.Nil), err
	}
	now := time.Now().UTC()
	_, err = tx.ExecContext(ctx, `
INSERT INTO dbo.OperationSystems
    (Name, Version, MaxNumberOfProcesses, MaxProcessMemorySize, Architecture, BuildNumber, UniqueId, CreatedOn, ModifiedOn)
VALUES (@p1,@p2,@p3,@p4,@p5,@p6,@p7,@p8,@p8)`, osInfo.Name, osInfo.Version,
		osInfo.MaxNumberOfProcesses, osInfo.MaxProcessMemorySize, osInfo.Architecture, osInfo.BuildNumber, uniqueID, now)
	if err != nil {
		return response(7, "operating system registration failed", uuid.Nil), err
	}
	if err := tx.Commit(); err != nil {
		return response(7, "operating system registration failed", uuid.Nil), err
	}
	return response(0, "", uniqueID), nil
}

func (store *SQLServer) SetOperationMode(ctx context.Context, request httpapi.OperationModeRequest) (httpapi.Response, error) {
	if err := store.verifyAgentMachineContext(ctx, request.MachineUniqueID); err != nil {
		if errors.Is(err, errAgentMachineUnauthorized) || errors.Is(err, errAgentCompanyUnauthorized) {
			return responseError(2, err.Error())
		}
		return response(8, "database operation failed", uuid.Nil), err
	}
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return response(8, "database operation failed", uuid.Nil), err
	}
	defer tx.Rollback()
	var machinePK int
	err = tx.QueryRowContext(ctx, `SELECT Id FROM dbo.Machines WHERE UniqueId=@p1`, request.MachineUniqueID).Scan(&machinePK)
	if errors.Is(err, sql.ErrNoRows) {
		return responseError(8, "machine does not exist")
	}
	if err != nil {
		return response(8, "machine lookup failed", uuid.Nil), err
	}
	var operationSystemPK int
	err = tx.QueryRowContext(ctx, `SELECT Id FROM dbo.OperationSystems WHERE UniqueId=@p1`, request.OperationSystemUniqueID).Scan(&operationSystemPK)
	if errors.Is(err, sql.ErrNoRows) {
		return responseError(9, "operating system does not exist")
	}
	if err != nil {
		return response(9, "operating system lookup failed", uuid.Nil), err
	}

	mode := request.OperationMode
	mode.EnvironmentVariables = ""
	var existingID, existingOSID int
	var bootMode, environmentVariables, logicalDrives, serialNumber, systemDirectory sql.NullString
	var secure bool
	err = tx.QueryRowContext(ctx, `
SELECT Id, OperationSystemId, BootMode, EnvironmentVariables, LogicalDrives, Secure, SerialNumber, SystemDirectory
FROM dbo.MachineOperationSystems WITH (UPDLOCK, HOLDLOCK) WHERE MachineId=@p1`, machinePK).
		Scan(&existingID, &existingOSID, &bootMode, &environmentVariables, &logicalDrives, &secure, &serialNumber, &systemDirectory)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return response(8, "operation mode lookup failed", uuid.Nil), err
	}
	if err == nil && existingOSID == operationSystemPK && nullableEquals(bootMode, mode.BootMode) && nullableEquals(environmentVariables, mode.EnvironmentVariables) && nullableEquals(logicalDrives, mode.LogicalDrives) && secure == mode.Secure && nullableEquals(serialNumber, mode.SerialNumber) && nullableEquals(systemDirectory, mode.SystemDirectory) {
		if err := tx.Commit(); err != nil {
			return response(10, "operation mode update failed", uuid.Nil), err
		}
		return response(0, "", uuid.Nil), nil
	}
	if existingID != 0 {
		_, err = tx.ExecContext(ctx, `
UPDATE dbo.MachineOperationSystems SET OperationSystemId=@p1, BootMode=@p2, EnvironmentVariables=@p3,
    LogicalDrives=@p4, Secure=@p5, SerialNumber=@p6, SystemDirectory=@p7
WHERE Id=@p8`, operationSystemPK, mode.BootMode, mode.EnvironmentVariables, mode.LogicalDrives,
			mode.Secure, mode.SerialNumber, mode.SystemDirectory, existingID)
	} else {
		_, err = tx.ExecContext(ctx, `
INSERT INTO dbo.MachineOperationSystems
    (BootMode, EnvironmentVariables, LogicalDrives, Secure, SerialNumber, SystemDirectory, MachineId, OperationSystemId)
VALUES (@p1,@p2,@p3,@p4,@p5,@p6,@p7,@p8)`, mode.BootMode, mode.EnvironmentVariables, mode.LogicalDrives,
			mode.Secure, mode.SerialNumber, mode.SystemDirectory, machinePK, operationSystemPK)
	}
	if err != nil {
		return response(10, "operation mode update failed", uuid.Nil), err
	}
	if err := tx.Commit(); err != nil {
		return response(10, "operation mode update failed", uuid.Nil), err
	}
	return response(0, "", uuid.Nil), nil
}

func nullableEquals(value sql.NullString, expected string) bool {
	return value.Valid && value.String == expected || !value.Valid && expected == ""
}

func (store *SQLServer) SetUser(ctx context.Context, request httpapi.UserRequest) (httpapi.Response, error) {
	if err := store.verifyAgentMachineContext(ctx, request.MachineUniqueID); err != nil {
		if errors.Is(err, errAgentMachineUnauthorized) || errors.Is(err, errAgentCompanyUnauthorized) {
			return responseError(2, err.Error())
		}
		return response(15, "database operation failed", uuid.Nil), err
	}
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return response(15, "database operation failed", uuid.Nil), err
	}
	defer tx.Rollback()
	var machinePK, companyPK int
	var currentUserID sql.NullInt64
	err = tx.QueryRowContext(ctx, `
SELECT Id, CompanyId, CurrentDomainUserId FROM dbo.Machines WITH (UPDLOCK, HOLDLOCK) WHERE UniqueId=@p1`, request.MachineUniqueID).
		Scan(&machinePK, &companyPK, &currentUserID)
	if errors.Is(err, sql.ErrNoRows) {
		return responseError(15, "machine does not exist")
	}
	if err != nil {
		return response(15, "machine lookup failed", uuid.Nil), err
	}

	if request.User.IsEmpty {
		if currentUserID.Valid {
			if _, err := tx.ExecContext(ctx, `UPDATE dbo.Machines SET CurrentDomainUserId=NULL WHERE Id=@p1`, machinePK); err != nil {
				return response(15, "user update failed", uuid.Nil), err
			}
		}
		if err := tx.Commit(); err != nil {
			return response(15, "user update failed", uuid.Nil), err
		}
		return response(0, "", uuid.Nil), nil
	}

	if currentUserID.Valid {
		var currentDomain, currentName string
		if err := tx.QueryRowContext(ctx, `SELECT DomainName, Name FROM dbo.DomainUsers WHERE Id=@p1`, currentUserID.Int64).Scan(&currentDomain, &currentName); err == nil && currentDomain == request.User.UserDomainName && currentName == request.User.UserName {
			var latestID int
			err = tx.QueryRowContext(ctx, `SELECT TOP (1) Id FROM dbo.MachineDomainUsers WHERE Machine_Id=@p1 ORDER BY LastDateTime DESC`, machinePK).Scan(&latestID)
			if err == nil {
				if _, err = tx.ExecContext(ctx, `UPDATE dbo.MachineDomainUsers SET LastDateTime=@p1 WHERE Id=@p2`, time.Now().UTC(), latestID); err != nil {
					return response(15, "user update failed", uuid.Nil), err
				}
				if err := tx.Commit(); err != nil {
					return response(15, "user update failed", uuid.Nil), err
				}
				return response(0, "", uuid.Nil), nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return response(15, "user history lookup failed", uuid.Nil), err
			}
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return response(15, "user lookup failed", uuid.Nil), err
		}
	}

	var domainUserID int
	err = tx.QueryRowContext(ctx, `
SELECT TOP (1) du.Id FROM dbo.DomainUsers AS du
JOIN dbo.MachineDomainUsers AS mdu ON mdu.DomainUser_Id=du.Id
JOIN dbo.Machines AS m ON m.Id=mdu.Machine_Id
WHERE m.CompanyId=@p1 AND du.DomainName=@p2 AND du.Name=@p3`, companyPK, request.User.UserDomainName, request.User.UserName).Scan(&domainUserID)
	if errors.Is(err, sql.ErrNoRows) {
		now := time.Now().UTC()
		err = tx.QueryRowContext(ctx, `INSERT INTO dbo.DomainUsers (DomainName, Name, CreatedOn, ModifiedOn) OUTPUT inserted.Id VALUES (@p1,@p2,@p3,@p3)`, request.User.UserDomainName, request.User.UserName, now).Scan(&domainUserID)
		if err != nil {
			return response(15, "user registration failed", uuid.Nil), err
		}
	} else if err != nil {
		return response(15, "user lookup failed", uuid.Nil), err
	}

	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `INSERT INTO dbo.MachineDomainUsers (FirstDateTime, LastDateTime, DomainUser_Id, Machine_Id) VALUES (@p1,@p1,@p2,@p3)`, now, domainUserID, machinePK); err != nil {
		return response(15, "user history update failed", uuid.Nil), err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE dbo.Machines SET CurrentDomainUserId=@p1 WHERE Id=@p2`, domainUserID, machinePK); err != nil {
		return response(15, "current user update failed", uuid.Nil), err
	}
	if err := tx.Commit(); err != nil {
		return response(15, "user update failed", uuid.Nil), err
	}
	return response(0, "", uuid.Nil), nil
}

func (store *SQLServer) SetProcess(ctx context.Context, request httpapi.ProcessRequest) (httpapi.Response, error) {
	var observedID int
	var err error
	if auth, ok := httpapi.AgentAuthFromContext(ctx); ok {
		err = store.db.QueryRowContext(ctx, `
SELECT mop.Id
FROM dbo.MachineObservedProcesses AS mop
JOIN dbo.Machines AS m ON m.Id=mop.MachineId
JOIN dbo.StructureUnits AS su ON su.Id=m.CompanyId
WHERE mop.UniqueId=@p1 AND m.UniqueId=@p2 AND su.UniqueId=@p3`,
			request.Process.MachineObservableUniqueID, auth.MachineUniqueID, auth.CompanyUniqueID).Scan(&observedID)
	} else {
		err = store.db.QueryRowContext(ctx, `SELECT Id FROM dbo.MachineObservedProcesses WHERE UniqueId=@p1`, request.Process.MachineObservableUniqueID).Scan(&observedID)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return responseError(11, "observed process does not exist")
	}
	if err != nil {
		return response(11, "observed process lookup failed", uuid.Nil), err
	}
	_, err = store.db.ExecContext(ctx, `INSERT INTO dbo.Processes (Name, Status, DateTime, MachineObservedProcessId) VALUES (@p1,@p2,@p3,@p4)`, request.Process.Name, request.Process.Status, request.Process.DateTime, observedID)
	if err != nil {
		return response(12, "process event could not be saved", uuid.Nil), err
	}
	return response(0, "", uuid.Nil), nil
}
