# chit-demo-api

A small HTTP API that charges per call with [Chit](https://github.com/JaDi03/chit): each paid
request carries a signed receipt, and the API collects all of them later in one `Settle`
transaction on Gno.land. Run it to see Chit work end to end, or copy `main.go` as the start of
your own paid API.

| Route | Price | Answer |
|---|---|---|
| `GET /health` | free | network, realm, receivers and prices |
| `GET /weather?city=Tokyo` | 1000 ugnot | sample weather for the city |
| `GET /doc` | 2000 ugnot | a sample document |

The answers are fixed sample data. What is real is the payment: the receipts, the channel and
the `Settle` transaction on chain.

## Run it

Needs Go 1.26 or newer. Pick the address that gets paid, as `g1...:10000` (all of it):

```sh
git clone https://github.com/JaDi03/chit-demo-api.git
cd chit-demo-api
go run . -network onyx-1 -splits g1youraddress...:10000
```

Without payment, a paid route answers `402 Payment Required` with Chit's offer:

```sh
curl -i http://127.0.0.1:8080/health
curl -i http://127.0.0.1:8080/weather
```

`-network` is `onyx-1` (testnet), `gnoland-1` or `dev` (a local `gnodev`). `-addr` sets the
listen address (default `127.0.0.1:8080`), `-db` the file that keeps the receipts (default
`chit.db`), and `-weather-price` and `-doc-price` the prices.

## Split each payment

`-splits` takes up to 4 receivers whose shares, in basis points, add up to 10000. With this, 80%
of every payment goes to the first address and 20% to the second, in the same `Settle`:

```sh
go run . -network onyx-1 -splits g1author...:8000,g1operator...:2000
```

To run two APIs side by side, give the second its own port and receipt file:

```sh
go run . -network onyx-1 -addr 127.0.0.1:8081 -db b.db -splits g1author...:8000,g1operator...:2000
```

An agent paying both opens one channel with each.

## Collect

The API collects with a `gnokey` key that holds GNOT for gas. Give its name with `-settle-key`
and its password in `PROVIDER_KEY_PASSWORD` (in PowerShell, `$env:PROVIDER_KEY_PASSWORD = "..."`):

```sh
export PROVIDER_KEY_PASSWORD=...
go run . -network onyx-1 -splits g1youraddress...:10000 -settle-key provider \
  -settle-gas-wanted 30000000 -settle-gas-fee 100000ugnot
```

Type `settle` and press Enter to collect every channel now, or add `-settle-every 1h`. The key
only pays the gas: the coins go to the `-splits` receivers. `-gnokey-home` points to another
`gnokey` home.

## Pay it

With the `chit` command and an agent session (setup in
[Chit's docs/agent.md](https://github.com/JaDi03/chit/blob/main/docs/agent.md)):

```sh
chit -network onyx-1 -key agent-session -owner g1owner... -max-price 2000 -deposit 100000 \
  -open-gas-wanted 30000000 -open-gas-fee 100000ugnot pay "http://127.0.0.1:8080/weather?city=Tokyo"
```

The first call opens a channel; the next ones pay with receipts only.

## Deploy

Run both `weather` and `doc` instances on a Linux server with Docker Compose:

1. Clone the repository and create `.env` from `.env.example`:

   ```sh
   git clone https://github.com/JaDi03/chit-demo-api.git
   cd chit-demo-api
   cp .env.example .env
   ```

   Edit `.env` with your network (`onyx-1` or `gnoland-1`), receiver addresses in `WEATHER_SPLITS` and `DOC_SPLITS`, settlement key names and passwords, and your two HTTPS domains (`CHIT_WEATHER_SITE`, `CHIT_DOC_SITE`).

2. Build the image:

   ```sh
   docker compose build
   ```

3. Create each settlement key inside the shared `/gnokey` volume:

   ```sh
   docker compose run --rm --entrypoint gnokey weather add weather-provider -home /gnokey
   docker compose run --rm --entrypoint gnokey weather add doc-provider -home /gnokey
   docker compose run --rm --entrypoint gnokey weather list -home /gnokey
   ```

   Fund each created address with a small amount of GNOT for gas. These keys only pay transaction gas for `Settle`: the channel funds go directly to the addresses in `WEATHER_SPLITS` and `DOC_SPLITS`.

4. Start both API services:

   ```sh
   docker compose up -d
   ```

   Both containers bind only to `127.0.0.1` (`WEATHER_PORT` and `DOC_PORT`, defaulting to `8181` and `8182`).

5. Expose them over HTTPS with Caddy:

   - If the server already runs Caddy, export `CHIT_WEATHER_SITE`, `CHIT_WEATHER_PORT`, `CHIT_DOC_SITE`, and `CHIT_DOC_PORT` for the Caddy service, add this line to its Caddyfile, and reload Caddy:

     ```caddyfile
     import /path/to/chit-demo-api/deploy/Caddyfile
     ```

   - If the server has no Caddy yet, start the optional proxy container:

     ```sh
     docker compose --profile proxy up -d
     ```

6. Collect receipts on demand from either container:

   ```sh
   docker compose attach weather
   ```

   Type `settle` and press Enter to submit `SettleAll`. Detach without stopping the container with `Ctrl-p Ctrl-q`.

## Test

```sh
go test ./...
```

## License

MIT, see [LICENSE](LICENSE).
