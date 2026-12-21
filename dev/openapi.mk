.PHONY: generate-openapi-go check-openapi-go
generate-openapi-go:
	go tool oapi-codegen -config openapi/go.yaml openapi/forge-pages.yaml > libs/wire/api.gen.go
check-openapi-go:
	@tmp=$$(mktemp); trap 'rm -f "$$tmp"' EXIT; go tool oapi-codegen -config openapi/go.yaml openapi/forge-pages.yaml > "$$tmp" && diff -u libs/wire/api.gen.go "$$tmp"
