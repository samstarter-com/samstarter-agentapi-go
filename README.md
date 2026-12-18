# SamStarter Agent API (Go 1.27 migration)

A Go implementation of the existing ASP.NET Agent API. It preserves the `/agent/api` route family and SQL Server schema; it does not run EF migrations or modify database structure. Apply the Web API's single `InitialCreate` EF migration before starting this service. The original .NET project remains in `../samstarter-agentapi` as a rollback/reference implementation.

## Run

Required configuration is the ADO.NET-style `ConnectionStrings__DefaultConnection` string. `HTTP_ADDR` defaults to `:8080`.

```powershell
$env:ConnectionStrings__DefaultConnection = 'Server=localhost,1433;Database=SamStarter;User Id=sa;Password=<secret>;TrustServerCertificate=True'
go run ./cmd/agentapi
```

Do not put real passwords in shell history or source control. The local Compose stack injects the database connection into the container environment.

## Routes

- `GET /healthz`: HTTP 200 when the HTTP process responds.
- `GET /livez`: HTTP 200 when the process responds.
- `GET /readyz`: HTTP 200 after SQL Server ping, otherwise HTTP 503.
- `POST /agent/api/enrollment/start`: exchanges a 15-minute, single-use enrollment code and Ed25519 public key for the company GUID, machine GUID, and a 24-hour machine credential.
- The existing agent routes remain under `/agent/api`: company check, machines, software, operation systems/mode, users, and processes.
- Strict mode requires `X-Agent-Device-ID`, `X-Agent-Credential`, `X-Agent-Timestamp`, `X-Agent-Nonce`, and `X-Agent-Signature` on inventory requests. It is enabled by default.

Responses retain the existing `code`, `message`, and `uniqueId` fields; operations return an HTTP 200 envelope for application-level outcomes, as the ASP.NET controllers do. Invalid JSON and invalid GUID path values return HTTP 400.

## Container

Build with `docker build -t samstarter-agentapi-go .`. The image listens on port 8080. The SQL driver accepts the existing semicolon-delimited connection string and translates it to its native DSN. No request-body or connection-string values are logged.

## Verification

`go test ./...` runs mocked HTTP contract tests and connection-string parsing tests. Against a database, test using the isolated local Compose SQL Server before directing any agent client to the service. In particular, do not `PUT /machines` or `PUT /softwares` against a live company unless inventory registration is intended.
