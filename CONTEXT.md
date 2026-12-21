# Context

## Adding dependencies

Go dependencies are vendored: after `go get` (in `backend/`), run `go mod tidy && go mod vendor` and commit `vendor/` alongside
`go.mod`/`go.sum` (the nix build uses `vendorHash = null`, so no hash needs updating). Frontend dependencies are
managed with bun: after `bun add` (in `frontend/`), commit `frontend/bun.lock`, then in `flake.nix` set the `nodeModules` `outputHash` to
`lib.fakeHash`, run `nix build`, and replace it with the `got:` hash nix reports.
