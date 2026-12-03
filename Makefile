.PHONY: help local-up local-down local-sim \
        tf-plan tf-apply tf-destroy \
        aks-creds aks-start aks-stop aks-power aks-ip aks-status aks-logs aks-sim aks-verify \
        acr-push ingress-install k8s-deploy

RG          ?= rg-ev-csms-dev
AKS         ?= aks-ev-csms-dev
NS          ?= ev-csms
TF_DIR      := infra/terraform
STATIONS    ?= 50
SAMPLES     ?= 5

help: ## Show available commands
	@grep -E "^[a-zA-Z0-9_-]+:.*?## .*$$" $(MAKEFILE_LIST) | \
		awk "BEGIN {FS = \":.*?## \"}; {printf \"  \033[36m%-16s\033[0m %s\\n\", \$$1, \$$2}"

local-up: ## Build and start full stack locally via Docker Compose
	docker compose up -d --build
	docker compose ps

local-down: ## Stop local Docker Compose stack
	docker compose down

local-sim: ## Run OCPP load simulation against local Docker gateway
	cd simulator-go && go run . -url "ws://localhost:8080/ocpp" -stations $(STATIONS) -samples $(SAMPLES) -interval 1s -ramp 20ms

tf-plan: ## Validate and preview Terraform changes
	cd $(TF_DIR) && terraform init && terraform validate && terraform plan

tf-apply: ## Provision Azure RG, ACR, AKS, and AcrPull RBAC
	cd $(TF_DIR) && terraform init && terraform apply

tf-destroy: ## Destroy all Azure cloud resources
	cd $(TF_DIR) && terraform destroy

acr-push: ## Build local images and push gateway:v1 & backend:v1 to ACR
	@ACR_NAME=$$(cd $(TF_DIR) && terraform output -raw acr_name); \
	ACR_SERVER=$$(cd $(TF_DIR) && terraform output -raw acr_login_server); \
	az acr login --name "$$ACR_NAME"; \
	docker compose build gateway backend; \
	docker tag server-for-electric-vehicle-charging-stations-gateway:latest "$$ACR_SERVER/gateway:v1"; \
	docker tag server-for-electric-vehicle-charging-stations-backend:latest "$$ACR_SERVER/backend:v1"; \
	docker push "$$ACR_SERVER/gateway:v1"; \
	docker push "$$ACR_SERVER/backend:v1"; \
	az acr repository list --name "$$ACR_NAME" -o table

ingress-install: ## Install NGINX Ingress Controller into AKS
	kubectl apply -f https://raw.githubusercontent.com/kubernetes/ingress-nginx/controller-v1.12.1/deploy/static/provider/cloud/deploy.yaml
	@echo "Waiting for Azure LoadBalancer public IP..."
	kubectl -n ingress-nginx rollout status deployment/ingress-nginx-controller --timeout=180s

k8s-deploy: ## Apply all Kubernetes manifests from k8s/
	kubectl apply -f k8s/
	kubectl -n $(NS) get pods,pvc,ingress

aks-creds: ## Configure kubectl context for AKS
	az aks get-credentials --resource-group $(RG) --name $(AKS) --overwrite-existing

aks-power: ## Show AKS cluster power state (Running / Stopped)
	az aks show -g $(RG) -n $(AKS) --query "{name:name, power:powerState.code, state:provisioningState}" -o table

aks-start: ## Resume stopped AKS cluster and refresh kubeconfig
	az aks start --resource-group $(RG) --name $(AKS)
	@$(MAKE) aks-creds
	kubectl -n $(NS) get pods

aks-stop: ## Pause AKS compute node to save Azure credits
	az aks stop --resource-group $(RG) --name $(AKS)

aks-ip: ## Print public AKS Ingress IP and Swagger URL
	@IP=$$(kubectl -n ingress-nginx get svc ingress-nginx-controller -o jsonpath="{.status.loadBalancer.ingress[0].ip}"); \
	echo "Public IP:  $$IP"; \
	echo "Swagger UI: http://$$IP/docs"; \
	echo "OCPP WS:    ws://$$IP/ocpp"

aks-status: ## Show all pods, services, ingress, and PVC in ev-csms
	kubectl -n $(NS) get pods,svc,ingress,pvc

aks-logs: ## Show recent logs from all gateway replicas (with pod prefix)
	kubectl -n $(NS) logs -l app=gateway --prefix --tail=10

aks-sim: ## Run OCPP load simulation against live Azure AKS cluster
	@IP=$$(kubectl -n ingress-nginx get svc ingress-nginx-controller -o jsonpath="{.status.loadBalancer.ingress[0].ip}"); \
	echo "Running simulation -> ws://$$IP/ocpp (stations=$(STATIONS), samples=$(SAMPLES))"; \
	cd simulator-go && go run . -url "ws://$$IP/ocpp" -stations $(STATIONS) -samples $(SAMPLES) -interval 1s -ramp 20ms

aks-verify: ## Check /healthz and latest recorded transactions on AKS
	@IP=$$(kubectl -n ingress-nginx get svc ingress-nginx-controller -o jsonpath="{.status.loadBalancer.ingress[0].ip}"); \
	echo "=== Healthcheck (http://$$IP/healthz) ==="; \
	curl -s "http://$$IP/healthz"; echo ""; \
	echo "=== Latest Transactions (http://$$IP/api/transactions) ==="; \
	curl -s "http://$$IP/api/transactions" | head -c 400; echo ""
