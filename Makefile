.PHONY: build test generate install-yaml

build:
	go build ./...

test:
	go test ./...

generate:
	go run sigs.k8s.io/controller-tools/cmd/controller-gen@v0.23.0 object crd paths=./api/... output:crd:dir=charts/gpulease-hub/crds

install-yaml:
	cat charts/gpulease-hub/crds/*.yaml > install/hub/10-crds.yaml
	helm template gpulease-hub charts/gpulease-hub --kube-version 1.37.0 -n gpulease --show-only templates/hub.yaml --set image.repository=REPLACE_WITH_REGISTRY/gpulease-hub --set image.tag=REPLACE_WITH_TAG > install/hub/20-hub.yaml
	helm template gpulease-hub charts/gpulease-hub --kube-version 1.37.0 -n gpulease --show-only templates/default-policy.yaml --set image.repository=x --set image.tag=x > install/hub/40-approval-policy.yaml
	helm template gpulease-hub charts/gpulease-hub --kube-version 1.37.0 -n gpulease --show-only templates/access.yaml --set image.repository=x --set image.tag=x > install/hub/50-access.yaml
	helm template gpulease-hub charts/gpulease-hub --kube-version 1.37.0 -n gpulease --show-only templates/default-rolemapping.yaml --set image.repository=x --set image.tag=x > install/hub/60-role-mapping.yaml
	helm template gpulease-agent charts/gpulease-agent -n gpulease --set clusterName=REPLACE_WITH_CLUSTER_NAME --set image.repository=REPLACE_WITH_REGISTRY/gpulease-agent --set image.tag=REPLACE_WITH_TAG > install/agent/20-agent.yaml

-include lab/lab.mk
