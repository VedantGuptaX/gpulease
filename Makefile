.PHONY: build test generate

build:
	go build ./...

test:
	go test ./...

generate:
	go run sigs.k8s.io/controller-tools/cmd/controller-gen@v0.23.0 object crd paths=./api/... output:crd:dir=charts/gpulease-hub/crds

-include lab/lab.mk
