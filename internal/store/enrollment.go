package store

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"samstarter-agentapi-go/internal/httpapi"

	"github.com/google/uuid"
)

var (
	errAgentMachineUnauthorized = errors.New("agent credential is not authorized for this machine")
	errAgentCompanyUnauthorized = errors.New("agent credential is not authorized for this company")
)

func (store *SQLServer) StartEnrollment(ctx context.Context, request httpapi.EnrollmentStartRequest) (httpapi.EnrollmentStartResponse, error) {
	code := strings.TrimSpace(request.EnrollmentCode)
	if code == "" {
		return httpapi.EnrollmentStartResponse{Response: httpapi.Response{Code: 1}}, httpapi.ErrEnrollmentInvalid
	}
	publicKey, err := base64.RawStdEncoding.DecodeString(request.PublicKey)
	if err != nil || len(publicKey) != ed25519.PublicKeySize {
		publicKey, err = base64.StdEncoding.DecodeString(request.PublicKey)
	}
	if err != nil || len(publicKey) != ed25519.PublicKeySize {
		return httpapi.EnrollmentStartResponse{Response: httpapi.Response{Code: 1}}, httpapi.ErrEnrollmentInvalid
	}

	codeHashBytes := sha256.Sum256([]byte(code))
	codeHash := hex.EncodeToString(codeHashBytes[:])
	now := time.Now().UTC()
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return httpapi.EnrollmentStartResponse{Response: httpapi.Response{Code: 1}}, err
	}
	defer tx.Rollback()

	var codeCompany uuid.UUID
	var codeExpires time.Time
	var codeUsed, codeRevoked sql.NullTime
	err = tx.QueryRowContext(ctx, `
SELECT CompanyUniqueId, ExpiresAt, UsedOn, RevokedOn
FROM dbo.AgentEnrollmentCodes WITH (UPDLOCK, HOLDLOCK)
WHERE CodeHash=@p1`, codeHash).Scan(&codeCompany, &codeExpires, &codeUsed, &codeRevoked)
	if errors.Is(err, sql.ErrNoRows) {
		return httpapi.EnrollmentStartResponse{Response: httpapi.Response{Code: 1}}, httpapi.ErrEnrollmentInvalid
	}
	if err != nil {
		return httpapi.EnrollmentStartResponse{Response: httpapi.Response{Code: 1}}, err
	}
	if codeCompany == uuid.Nil || codeUsed.Valid || codeRevoked.Valid || codeExpires.Before(now) {
		return httpapi.EnrollmentStartResponse{Response: httpapi.Response{Code: 1}}, httpapi.ErrEnrollmentInvalid
	}

	machineID := request.MachineUniqueID
	if machineID == uuid.Nil {
		machineID = uuid.New()
	}
	if request.MachineUniqueID != uuid.Nil {
		var existingCompany uuid.UUID
		var disabled bool
		err = tx.QueryRowContext(ctx, `
SELECT su.UniqueId, m.IsDisabled
FROM dbo.Machines AS m
JOIN dbo.StructureUnits AS su ON su.Id=m.CompanyId
WHERE m.UniqueId=@p1`, machineID).Scan(&existingCompany, &disabled)
		if errors.Is(err, sql.ErrNoRows) {
			var deleted bool
			checkErr := tx.QueryRowContext(ctx, `SELECT CASE WHEN EXISTS (SELECT 1 FROM dbo.DeletedMachines WHERE UniqueId=@p1) THEN 1 ELSE 0 END`, machineID).Scan(&deleted)
			if checkErr != nil {
				return httpapi.EnrollmentStartResponse{Response: httpapi.Response{Code: 1}}, checkErr
			}
			if deleted {
				return httpapi.EnrollmentStartResponse{Response: httpapi.Response{Code: 1}}, httpapi.ErrEnrollmentInvalid
			}
		} else if err != nil {
			return httpapi.EnrollmentStartResponse{Response: httpapi.Response{Code: 1}}, err
		} else if err := validateEnrollmentMachine(codeCompany, existingCompany, disabled); err != nil {
			return httpapi.EnrollmentStartResponse{Response: httpapi.Response{Code: 1}}, err
		}
	}
	credentialBytes := make([]byte, 32)
	if _, err := rand.Read(credentialBytes); err != nil {
		return httpapi.EnrollmentStartResponse{Response: httpapi.Response{Code: 1}}, err
	}
	credential := base64.RawURLEncoding.EncodeToString(credentialBytes)
	credentialHashBytes := sha256.Sum256([]byte(credential))
	credentialHash := hex.EncodeToString(credentialHashBytes[:])
	credentialExpires := now.Add(24 * time.Hour)
	credentialID := uuid.New()

	if _, err := tx.ExecContext(ctx, `UPDATE dbo.AgentEnrollmentCodes SET UsedOn=@p1 WHERE CodeHash=@p2`, now, codeHash); err != nil {
		return httpapi.EnrollmentStartResponse{Response: httpapi.Response{Code: 1}}, err
	}
	publicKeyText := base64.StdEncoding.EncodeToString(publicKey)
	if _, err := tx.ExecContext(ctx, `
INSERT INTO dbo.AgentMachineCredentials
    (Id, CompanyUniqueId, MachineUniqueId, PublicKeyBase64, CredentialHash, IssuedAt, ExpiresAt, RevokedOn)
VALUES (@p1,@p2,@p3,@p4,@p5,@p6,@p7,NULL)`,
		credentialID, codeCompany, machineID, publicKeyText, credentialHash, now, credentialExpires); err != nil {
		return httpapi.EnrollmentStartResponse{Response: httpapi.Response{Code: 1}}, err
	}
	if err := tx.Commit(); err != nil {
		return httpapi.EnrollmentStartResponse{Response: httpapi.Response{Code: 1}}, err
	}

	return httpapi.EnrollmentStartResponse{
		Response:            httpapi.Response{Code: 0, UniqueID: machineID},
		CompanyUniqueID:     codeCompany,
		MachineUniqueID:     machineID,
		Credential:          credential,
		CredentialExpiresAt: credentialExpires,
	}, nil
}

func (store *SQLServer) VerifyAgentRequest(ctx context.Context, deviceID, credential, method, path, timestamp, nonce, bodyHash, signatureText string) (httpapi.AgentAuth, error) {
	machineID, err := uuid.Parse(deviceID)
	if err != nil {
		return httpapi.AgentAuth{}, httpapi.ErrAgentAuthentication
	}
	credential = strings.TrimSpace(credential)
	if credential == "" || nonce == "" || bodyHash == "" {
		return httpapi.AgentAuth{}, httpapi.ErrAgentAuthentication
	}
	credentialHashBytes := sha256.Sum256([]byte(credential))
	credentialHash := hex.EncodeToString(credentialHashBytes[:])

	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return httpapi.AgentAuth{}, err
	}
	defer tx.Rollback()

	var credentialID uuid.UUID
	var companyID uuid.UUID
	var credentialMachineID uuid.UUID
	var publicKeyText string
	var expiresAt time.Time
	var revoked sql.NullTime
	err = tx.QueryRowContext(ctx, `
SELECT Id, CompanyUniqueId, MachineUniqueId, PublicKeyBase64, ExpiresAt, RevokedOn
FROM dbo.AgentMachineCredentials WITH (UPDLOCK, HOLDLOCK)
WHERE CredentialHash=@p1 AND MachineUniqueId=@p2`, credentialHash, machineID).Scan(&credentialID, &companyID, &credentialMachineID, &publicKeyText, &expiresAt, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return httpapi.AgentAuth{}, httpapi.ErrAgentAuthentication
	}
	if err != nil {
		return httpapi.AgentAuth{}, err
	}
	if revoked.Valid || expiresAt.Before(time.Now().UTC()) {
		return httpapi.AgentAuth{}, httpapi.ErrAgentAuthentication
	}

	var nonceExists int
	err = tx.QueryRowContext(ctx, `SELECT CASE WHEN EXISTS (SELECT 1 FROM dbo.AgentRequestNonces WHERE CredentialId=@p1 AND Nonce=@p2) THEN 1 ELSE 0 END`, credentialID, nonce).Scan(&nonceExists)
	if err != nil {
		return httpapi.AgentAuth{}, err
	}
	if nonceExists != 0 {
		return httpapi.AgentAuth{}, httpapi.ErrAgentAuthentication
	}

	publicKey, err := base64.StdEncoding.DecodeString(publicKeyText)
	if err != nil {
		publicKey, err = base64.RawStdEncoding.DecodeString(publicKeyText)
	}
	if err != nil || len(publicKey) != ed25519.PublicKeySize {
		return httpapi.AgentAuth{}, httpapi.ErrAgentAuthentication
	}
	signature, err := base64.RawURLEncoding.DecodeString(signatureText)
	if err != nil || len(signature) != ed25519.SignatureSize {
		signature, err = base64.StdEncoding.DecodeString(signatureText)
	}
	if err != nil || len(signature) != ed25519.SignatureSize {
		return httpapi.AgentAuth{}, httpapi.ErrAgentAuthentication
	}
	canonical := strings.Join([]string{method, path, timestamp, nonce, bodyHash}, "\n")
	if !ed25519.Verify(ed25519.PublicKey(publicKey), []byte(canonical), signature) {
		return httpapi.AgentAuth{}, httpapi.ErrAgentAuthentication
	}

	if _, err := tx.ExecContext(ctx, `INSERT INTO dbo.AgentRequestNonces (CredentialId, Nonce, UsedAt) VALUES (@p1,@p2,@p3)`, credentialID, nonce, time.Now().UTC()); err != nil {
		return httpapi.AgentAuth{}, err
	}
	if err := tx.Commit(); err != nil {
		return httpapi.AgentAuth{}, err
	}
	return httpapi.AgentAuth{CompanyUniqueID: companyID, MachineUniqueID: credentialMachineID}, nil
}

func (store *SQLServer) RevokeAgentCredential(ctx context.Context, credentialHash string) error {
	_, err := store.db.ExecContext(ctx, `UPDATE dbo.AgentMachineCredentials SET RevokedOn=@p1 WHERE CredentialHash=@p2`, time.Now().UTC(), credentialHash)
	return err
}

func (store *SQLServer) verifyAgentMachineContext(ctx context.Context, machineID uuid.UUID) error {
	auth, ok := httpapi.AgentAuthFromContext(ctx)
	if !ok {
		return nil
	}
	if auth.MachineUniqueID == uuid.Nil || auth.MachineUniqueID != machineID {
		return errAgentMachineUnauthorized
	}
	var companyID uuid.UUID
	err := store.db.QueryRowContext(ctx, `
SELECT su.UniqueId
FROM dbo.Machines AS m
JOIN dbo.StructureUnits AS su ON su.Id=m.CompanyId
WHERE m.UniqueId=@p1`, machineID).Scan(&companyID)
	if errors.Is(err, sql.ErrNoRows) {
		return errAgentMachineUnauthorized
	}
	if err != nil {
		return err
	}
	if auth.CompanyUniqueID == uuid.Nil || auth.CompanyUniqueID != companyID {
		return errAgentCompanyUnauthorized
	}
	return nil
}

func validateEnrollmentMachine(codeCompany, existingCompany uuid.UUID, disabled bool) error {
	if disabled {
		return httpapi.ErrEnrollmentInvalid
	}
	if existingCompany != uuid.Nil && existingCompany != codeCompany {
		return httpapi.ErrEnrollmentInvalid
	}
	return nil
}

func (store *SQLServer) PurgeAgentRequestNonces(ctx context.Context, olderThan time.Time) error {
	const batchSize = 1000
	for {
		result, err := store.db.ExecContext(ctx, `DELETE TOP (1000) FROM dbo.AgentRequestNonces WHERE UsedAt < @p1`, olderThan)
		if err != nil {
			return err
		}
		deleted, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if deleted < batchSize {
			return nil
		}
	}
}

func (store *SQLServer) fingerprintCredential(credential string) string {
	hash := sha256.Sum256([]byte(credential))
	return fmt.Sprintf("%x", hash)
}
