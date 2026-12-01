# Diplomacy API

A Go HTTP API for playing Diplomacy. It stores maps and games in MongoDB, resolves simultaneous orders, and renders the current board as a PNG. Run it locally on port 8080 or deploy it to AWS Lambda behind API Gateway.

## Run the tests

From the repo root, use Go 1.26.2 or later. The tests use board fixtures and can run without AWS credentials or a MongoDB server.

```sh
make test
```

## Start the local API

The local server uses the same MongoDB and AWS services as Lambda. For a new environment, follow [Deploy to AWS](#deploy-to-aws) first.

1. Provide a reachable MongoDB instance with read/write access to the `diplomacy` database. In AWS Secrets Manager, set the value of `diplomacy-credentials` to a JSON object such as `{"mongodb:connection-string":"mongodb://localhost:27017"}`. Use a URI reachable from Lambda for scheduled turns.
2. Configure AWS credentials for the API's region (default `us-west-2`). The local identity needs access to read the secret, read/write map images in S3, create/delete EventBridge schedules, pass the scheduler role, and send turn notifications to SQS.
3. From an initialized Terraform checkout, load the deployed resource identifiers and start the server. You can also set these variables directly.

```sh
export AWS_REGION=us-west-2
export TURN_SCHEDULE_ROLE_ARN=$(terraform -chdir=terraform output -raw turn_scheduler_role_arn)
export TURN_SCHEDULE_LAMBDA_ARN=$(terraform -chdir=terraform output -raw turn_schedule_lambda_arn)
export EVENTS_QUEUE_URL=$(terraform -chdir=terraform output -raw events_queue_url)
go run ./cmd/local
```

## Play a turn

Use the game ID and current turn ID for the power you control. Set `baseUrl` to `http://localhost:8080/v1` locally or to the deployed API's `base_url`.

```http
### Submit France's orders
POST {{baseUrl}}/games/{{gameId}}/turns/{{turnId}}/orders
Content-Type: application/json

{
  "playerName": "France",
  "value": "A par - bur, F bre - H, A mar - spa"
}
```

Each power submits one comma-separated order sheet per turn. Check each command’s `valid` and `error` fields. To revise orders, resend the complete sheet before the turn advances.

### Order notation

Use `A` for army, `F` for fleet, and the map's three-letter province IDs. Fleets entering split-coast provinces must specify the coast (e.g. `spa-nc`). Submit conditional retreats with movement orders and include builds or removals on Fall turns.

| Order | Example |
| --- | --- |
| Hold or move | `A par - H` · `A par - bur` |
| Support a hold or move | `A pic S A par - H` · `A pic S A par - bur` |
| Convoy and matching army move | `F eng C A lon - bel` · `A lon - bel via convoy` |
| Retreat if dislodged | `A R bur - gas` |
| Build or disband | `F bre` · `D A par` |

See the [adjudication rules](assets/rules.md) and [tested examples and house rules](tests/testing.md).

For the full API, see the [route definitions](terraform/openapi.json) and [Go models](internal/models).

## Deploy to AWS

Use Terraform 1.4+, AWS CLI, Make, and `zip`. The default S3 backend stores state at `s3://diplomacy-api-terraform-state/diplomacy-api/terraform.tfstate`. Create the bucket once if it does not already exist. Both the state bucket and the `diplomacy-maps` image bucket need globally unique names. For another account, update bucket names in Terraform and the image bucket references in the map and board handlers.

```sh
aws s3api create-bucket --bucket diplomacy-api-terraform-state --region us-west-2 \
  --create-bucket-configuration LocationConstraint=us-west-2
terraform -chdir=terraform init
make publish
terraform -chdir=terraform output -raw base_url
```

When migrating existing local state, use `terraform -chdir=terraform init -migrate-state` for the init step. Review the plan at the `make publish` prompt. Terraform creates the API, Lambdas, scheduler role, queues, map bucket, and secret container. Supply the MongoDB URI as the secret value before using the API.

## Make targets

| Command | Effect |
| --- | --- |
| `make format` | Format Go source with `gofmt -w .` |
| `make tidy` | Update Go module dependencies with `go mod tidy` |
| `make build` | Format source, replace `dist/`, build `dist/local`, and package seven Linux ARM64 Lambda ZIPs |
| `make test` | Build and run the full test suite with `go test -count=1 -timeout=60s ./...` |
| `make run` | Build, test, and start the local API on port 8080 |
| `make publish` | Build, test, and run Terraform apply |
| `make setup` | Build, test, install, enable, and restart the Linux systemd service |

`make run` uses account-specific defaults in the [Makefile](Makefile). For systemd, adjust the user, paths, and AWS settings in the [service unit](diplomacy-api.service) before running `make setup`.
