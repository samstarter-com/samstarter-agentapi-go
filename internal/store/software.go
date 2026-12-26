package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"samstarter-agentapi-go/internal/httpapi"

	"github.com/google/uuid"
)

func (store *SQLServer) SetSoftware(ctx context.Context, request httpapi.SoftwareRequest) (httpapi.Response, error) {
	if err := store.verifyAgentMachineContext(ctx, request.MachineUniqueID); err != nil {
		if errors.Is(err, errAgentMachineUnauthorized) || errors.Is(err, errAgentCompanyUnauthorized) {
			return responseError(2, err.Error())
		}
		return response(14, "database operation failed", uuid.Nil), err
	}
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return response(14, "database operation failed", uuid.Nil), err
	}
	defer tx.Rollback()
	var machineID int
	if err := tx.QueryRowContext(ctx, `SELECT Id FROM dbo.Machines WHERE UniqueId=@p1`, request.MachineUniqueID).Scan(&machineID); errors.Is(err, sql.ErrNoRows) {
		return responseError(13, "machine does not exist")
	} else if err != nil {
		return response(13, "machine lookup failed", uuid.Nil), err
	}

	now := time.Now().UTC()
	for _, change := range request.Softwares {
		if !supportedSoftwareStatus(change.Status) {
			continue
		}
		softwareID, err := ensureSoftware(ctx, tx, change.Software, now)
		if err != nil {
			return response(14, "software catalog update failed", uuid.Nil), err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO dbo.MachineSoftwareHistories (MachineId, SoftwareId, Status, InstallDate, CreatedOn, ModifiedOn)
VALUES (@p1,@p2,@p3,@p4,@p5,@p5)`, machineID, softwareID, change.Status, change.Software.InstallDate, now); err != nil {
			return response(14, "software history update failed", uuid.Nil), err
		}
		if change.Status == 1 {
			if _, err := tx.ExecContext(ctx, `
INSERT INTO dbo.MachineSoftwares (MachineId, SoftwareId, InstallDate, CreatedOn, ModifiedOn)
VALUES (@p1,@p2,@p3,@p4,@p4)`, machineID, softwareID, change.Software.InstallDate, now); err != nil {
				return response(14, "machine software update failed", uuid.Nil), err
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, `
DELETE lms FROM dbo.LicenseMachineSoftwares AS lms
JOIN dbo.MachineSoftwares AS ms ON ms.Id=lms.MachineSoftwareId
WHERE ms.MachineId=@p1 AND ms.SoftwareId=@p2 AND ((ms.InstallDate=@p3) OR (ms.InstallDate IS NULL AND @p3 IS NULL))`, machineID, softwareID, change.Software.InstallDate); err != nil {
			return response(14, "licensed machine software removal failed", uuid.Nil), err
		}
		if _, err := tx.ExecContext(ctx, `
DELETE FROM dbo.MachineSoftwares WHERE MachineId=@p1 AND SoftwareId=@p2
AND ((InstallDate=@p3) OR (InstallDate IS NULL AND @p3 IS NULL))`, machineID, softwareID, change.Software.InstallDate); err != nil {
			return response(14, "machine software removal failed", uuid.Nil), err
		}
	}
	if err := tx.Commit(); err != nil {
		return response(14, "software update failed", uuid.Nil), err
	}
	return response(0, "", uuid.Nil), nil
}

func supportedSoftwareStatus(status int) bool {
	return status == 1 || status == 2
}

func ensureSoftware(ctx context.Context, tx *sql.Tx, software httpapi.Software, now time.Time) (int, error) {
	var publisherID any
	if software.Publisher != nil {
		name := software.Publisher.Name
		var id int
		err := tx.QueryRowContext(ctx, `SELECT TOP (1) Id FROM dbo.Publishers WITH (UPDLOCK, HOLDLOCK) WHERE LOWER(Name)=LOWER(@p1)`, name).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			err = tx.QueryRowContext(ctx, `INSERT INTO dbo.Publishers (Name) OUTPUT inserted.Id VALUES (@p1)`, name).Scan(&id)
		}
		if err != nil {
			return 0, err
		}
		publisherID = id
	}

	var softwareID int
	err := tx.QueryRowContext(ctx, `
SELECT TOP (1) s.Id FROM dbo.Softwares AS s WITH (UPDLOCK, HOLDLOCK)
LEFT JOIN dbo.Publishers AS p ON p.Id=s.PublisherId
WHERE s.Name=@p1 AND ((s.Version=@p2) OR (s.Version IS NULL AND @p2 IS NULL))
  AND ((s.WindowsInstaller=@p3) OR (s.WindowsInstaller IS NULL AND @p3 IS NULL))
  AND ((s.SystemComponent=@p4) OR (s.SystemComponent IS NULL AND @p4 IS NULL))
  AND ((s.ReleaseType=@p5) OR (s.ReleaseType IS NULL AND @p5 IS NULL))
  AND ((@p6 IS NULL AND s.PublisherId IS NULL) OR LOWER(p.Name)=LOWER(@p7))`, software.Name, software.Version,
		software.WindowsInstaller, software.SystemComponent, software.ReleaseType, publisherID, publisherName(software.Publisher)).Scan(&softwareID)
	if err == nil {
		return softwareID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	err = tx.QueryRowContext(ctx, `
INSERT INTO dbo.Softwares (Name, Version, PublisherId, SystemComponent, ReleaseType, WindowsInstaller, UniqueId, CreatedOn, ModifiedOn)
	OUTPUT inserted.Id VALUES (@p1,@p2,@p3,@p4,@p5,@p6,NEWID(),@p7,@p7)`, software.Name, software.Version, publisherID,
		software.SystemComponent, software.ReleaseType, software.WindowsInstaller, now).Scan(&softwareID)
	return softwareID, err
}

func publisherName(publisher *httpapi.Publisher) string {
	if publisher == nil {
		return ""
	}
	return publisher.Name
}
