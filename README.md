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

Open [diplomacy.http](diplomacy.http) in VS Code with REST Client. Select **Send Request** above each request you want to run. Named responses supply the map, game, and turn IDs. For AWS, set `@baseUrl` to the value of `terraform -chdir=terraform output -raw base_url`.

1. **Choose a map.** List the maps. If the classic map exists, copy its `id` into `@mapId`. Otherwise, send the create-map and image-upload requests. For Lambda, upload the PNG to `s3://diplomacy-maps/<mapId>.png` using S3.
2. **Create a game and claim powers.** The example sets seven players and daily turns at midnight UTC. Use 2–7 players, a positive number of days per turn, Unix seconds for `startDate`, a start hour of 0–23, and a UTC offset in hours. Set `externalId` for SQS channel notifications. Send the join request once per user. Omit `playerNames` for a random assignment.
3. **Open a turn and submit orders.** Check existing turns first. If the daily scheduler already opened one, set `@turnId` to the latest turn’s `id`. Otherwise, send the open-turn request. Submit one comma-separated sheet per power, check each command’s `valid` and `error` fields, and resend the whole sheet to revise it.

```http
### Submit France's orders
POST {{baseUrl}}/games/{{gameId}}/turns/{{turnId}}/orders
Content-Type: application/json

{
  "playerName": "France",
  "value": "A par - bur, F bre - H, A mar - spa"
}
```

Once every active power has submitted or the deadline passes, send the open-turn request again or wait for the daily check. Then fetch the board to see the result. Use the new turn ID for the next round.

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

## HTTP routes

Paths are relative to the `/v1` base URL. For `PUT`, send the full resource, including the matching body `id` for games and maps.

| Resource | Methods |
| --- | --- |
| `/maps` · `/maps/{mid}` | GET, POST collection · GET, PUT item (also DELETE on Lambda) |
| `/maps/{mid}/image` | GET PNG · POST PNG locally |
| `/games` · `/games/{gid}` | GET, POST collection · GET, PUT item (also DELETE locally) |
| `/games/{gid}/board` | GET rendered PNG |
| `/games/{gid}/players` · `/games/{gid}/players/{pid}` | GET, POST collection · GET, PUT, DELETE item (deactivates the power) |
| `/games/{gid}/turns` · `/games/{gid}/turns/{tid}` | GET, POST collection · GET, PUT, DELETE item |
| `/games/{gid}/turns/{tid}/orders` | GET sheets · POST or replace a power's sheet |
| Under `…/orders` | GET `/{oid}` for one sheet · GET `/commands` or `/{oid}/commands` for syntax checks |
| `/test` | GET Lambda smoke test |

The games list accepts the query parameters `external_id` and `in_progress`. For request and response fields, see the [Go models](internal/models). The [API Gateway route definitions](terraform/openapi.json) also declare image upload and game deletion, which currently work only through the local HTTP server.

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
| `make format` / `make tidy` | Format Go source / tidy Go module dependencies |
| `make build` | Format source, replace `dist/`, build `dist/local`, and package seven Linux ARM64 Lambda ZIPs |
| `make test` / `make run` | Build and run the full test suite / then start the local server |
| `make publish` | Build, test, and run Terraform apply |
| `make setup` | Build, test, install, enable, and restart the Linux systemd service |

`make run` uses account-specific defaults in the [Makefile](Makefile). For systemd, adjust the user, paths, and AWS settings in the [service unit](diplomacy-api.service) before running `make setup`.
