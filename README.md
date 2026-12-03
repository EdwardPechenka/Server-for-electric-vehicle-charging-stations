# EV Charging Station Management System (CSMS) on Azure AKS

[![Azure](https://img.shields.io/badge/Cloud-Microsoft_Azure-0078D4?logo=microsoftazure&logoColor=white)](https://azure.microsoft.com/)
[![Terraform](https://img.shields.io/badge/IaC-Terraform_v1.6+-844FBA?logo=terraform&logoColor=white)](https://www.terraform.io/)
[![Kubernetes](https://img.shields.io/badge/Orchestration-AKS_(Kubernetes)-326CE5?logo=kubernetes&logoColor=white)](https://kubernetes.io/)
[![Go](https://img.shields.io/badge/Gateway_%26_Simulator-Go-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Python](https://img.shields.io/badge/Backend-Python_FastAPI-009688?logo=fastapi&logoColor=white)](https://fastapi.tiangolo.com/)
[![Docker](https://img.shields.io/badge/Containers-Docker-2496ED?logo=docker&logoColor=white)](https://www.docker.com/)

A microservices-based **Electric Vehicle Charging Station Management System (CSMS)** implementing the **OCPP 1.6-J** WebSocket protocol, provisioned and deployed on **Microsoft Azure (AKS + ACR)** using **Terraform** and **Kubernetes**.

The platform decouples high-concurrency WebSocket station connections (Go) from business logic and relational persistence (Python FastAPI + PostgreSQL) via **Redis Pub/Sub**, includes a concurrent **Go OCPP load simulator**, and ships with a `Makefile` for one-command startup, verification, and cost-safe shutdown.

---

## Table of Contents

- [Overview](#overview)
- [Architecture](#architecture)
- [Key Engineering Decisions](#key-engineering-decisions)
- [Project Structure](#project-structure)
- [Prerequisites](#prerequisites)
- [Quick Start — Local Demo (Docker Compose)](#quick-start--local-demo-docker-compose)
- [Cloud Deployment — Azure AKS & Terraform](#cloud-deployment--azure-aks--terraform)
- [Verification & Load Testing](#verification--load-testing)
- [Day-to-Day Operations & Cost Control](#day-to-day-operations--cost-control)
- [Operational Runbooks](#operational-runbooks)
- [Clean Up](#clean-up)
- [Author](#author)

---

## Overview

Modern EV charging networks must handle persistent, bidirectional WebSocket connections from dozens or thousands of charge points while reliably recording energy consumption (`MeterValues`) and billing transactions (`StartTransaction` / `StopTransaction`).

This project demonstrates a complete cloud-native lifecycle:

- **Infrastructure as Code (Terraform):** Declarative provisioning of Azure Resource Group, private Azure Container Registry (ACR), managed AKS cluster (`swedencentral`), and Azure RBAC bindings.
- **Passwordless Image Delivery:** AKS pulls container images directly from ACR using its **Managed Identity** (`AcrPull` role) with `admin_enabled = false` and zero `imagePullSecrets`.
- **Horizontally Scaled OCPP Gateway:** Multiple stateless Go gateway replicas behind an NGINX Ingress Controller with extended WebSocket timeouts (`3600s`).
- **Persistent Cloud Storage:** PostgreSQL 16 backed by an Azure Managed Disk (`managed-csi` PVC) that survives pod restarts and cluster stop/start cycles.
- **Built-in Load Testing:** Concurrent Go simulator capable of spawning virtual charging stations to verify end-to-end throughput, load distribution, and data integrity.

---

## Architecture

```mermaid
flowchart TB
    subgraph Clients ["EV Charge Points / Load Test"]
        Sim["OCPP 1.6-J Stations<br/>(simulator-go over WebSocket)"]
        User["Operator / Browser<br/>(REST API & Swagger UI)"]
    end

    subgraph Azure ["Microsoft Azure — swedencentral (rg-ev-csms-dev)"]
        ACR[("Azure Container Registry<br/>Basic SKU | admin_enabled=false")]
        LB["Azure Standard Load Balancer<br/>Public IP :80"]

        subgraph AKS ["AKS Cluster (aks-ev-csms-dev | Azure CNI Overlay)"]
            Ingress["NGINX Ingress Controller<br/>WS timeout: 3600s"]

            subgraph NS ["Namespace: ev-csms"]
                GWSvc["Service: gateway (:8080)"]
                GW1["gateway pod #1 (Go)"]
                GW2["gateway pod #2 (Go)"]

                BESvc["Service: backend (:8000)"]
                BE["backend pod (FastAPI + Worker)"]

                Redis["Redis 7<br/>(Pub/Sub :6379)"]
                PG[("PostgreSQL 16<br/>(:5432)")]
                PVC[("Azure Managed Disk<br/>5Gi (managed-csi)")]
            end
        end
    end

    Sim -->|"ws://{PUBLIC_IP}/ocpp"| LB
    User -->|"http://{PUBLIC_IP}/api, /docs"| LB
    LB --> Ingress

    Ingress -->|"/ocpp (Prefix)"| GWSvc
    Ingress -->|"/api, /docs, /openapi.json, /healthz"| BESvc

    GWSvc --> GW1
    GWSvc --> GW2
    BESvc --> BE

    GW1 -->|"Publish OCPP events"| Redis
    GW2 -->|"Publish OCPP events"| Redis
    Redis -->|"Subscribe"| BE
    BE -->|"SQLAlchemy / Persistence"| PG
    PG --- PVC

    ACR -.->|"Managed Identity (AcrPull RBAC)"| AKS
```

![Azure Resource Visualizer](docs/images/azure-infra.png)

---

## Key Engineering Decisions

| Area | Decision | Rationale |
| :--- | :--- | :--- |
| **Security & RBAC** | `azurerm_role_assignment` (`AcrPull`) for AKS `kubelet_identity`, ACR `admin_enabled = false` | Eliminates static registry credentials and Kubernetes `imagePullSecrets`. |
| **Networking** | AKS **Azure CNI Overlay** + `ingress-nginx` | Avoids VNet IP exhaustion while exposing both WebSocket (`/ocpp`) and HTTP (`/api`, `/docs`) through a single public IP. |
| **WebSocket Stability** | `proxy-read-timeout: "3600"` & `proxy-send-timeout: "3600"` | Prevents NGINX from dropping idle long-lived OCPP charge point connections after the default 60s timeout. |
| **Scaling Semantics** | `gateway`: **2 replicas**; `backend`: **1 replica** | Go gateways are stateless and load-balanced across pods; Redis Pub/Sub uses fan-out delivery, so a single backend consumer prevents duplicate DB writes (migrating to Redis Streams / Consumer Groups enables multi-replica consumers). |
| **Storage Resilience** | `storageClassName: managed-csi` + `PGDATA=/var/lib/postgresql/data/pgdata` | Prevents PostgreSQL init failure caused by the default `lost+found` directory on mounted ext4 Azure Managed Disks; `strategy: Recreate` avoids `ReadWriteOnce` multi-attach deadlocks. |
| **FinOps / Cost Control** | AKS Free Tier, `Standard_B2ls_v2`, Azure Budget alert (`$15/mo` @ 80%), `az aks stop/start` | Keeps cloud spend minimal by deallocating compute nodes between demos while preserving PVC data and ACR images. |

---

## Project Structure

```text
.
├── Makefile                        # Short commands for local run, AKS demo, simulation & cleanup
├── docker-compose.yml              # Local multi-container stack for offline dev & fallback demo
├── README.md                       # Architecture, deployment, and verification guide
├── backend-py/                     # FastAPI REST API + Redis Pub/Sub consumer worker
│   ├── Dockerfile
│   ├── requirements.txt
│   └── app/
│       ├── main.py                 # HTTP endpoints (/healthz, /api/stations, /api/transactions)
│       ├── worker.py               # Redis Pub/Sub listener & OCPP transaction processor
│       ├── models.py               # SQLAlchemy ORM models
│       └── database.py             # PostgreSQL session & engine configuration
├── gateway-go/                     # OCPP 1.6-J WebSocket server (Go)
│   ├── Dockerfile
│   ├── cmd/
│   └── internal/
├── simulator-go/                   # Concurrent virtual EV station load generator (Go)
│   ├── main.go
│   ├── ocpp.go
│   └── station.go
├── infra/
│   └── terraform/                  # Azure Infrastructure as Code
│       ├── providers.tf            # azurerm (~> 4.0) & random (~> 3.6) provider config
│       ├── variables.tf            # Region (swedencentral) & node SKU (Standard_B2ls_v2)
│       ├── main.tf                 # RG, ACR, AKS (CNI Overlay), Managed Identity AcrPull RBAC
│       └── outputs.tf              # ACR login server, cluster name & kubeconfig command
├── k8s/                            # Kubernetes manifests for AKS
│   ├── 00-namespace.yaml           # ev-csms namespace
│   ├── 01-secret.yaml              # Database & Redis connection parameters
│   ├── 02-postgres.yaml            # Azure Managed Disk PVC + PostgreSQL 16 Deployment/Service
│   ├── 03-redis.yaml               # Redis 7 Deployment/Service
│   ├── 04-gateway.yaml             # Go OCPP Gateway (2 replicas) with HTTP probes
│   ├── 05-backend.yaml             # FastAPI Backend (1 replica) with HTTP probes
│   └── 06-ingress.yaml             # NGINX Ingress (WebSocket + regex path for /openapi.json)
└── docs/
    └── images/                     # Deployment, Kubernetes, ACR, and Swagger UI screenshots
```

---

## Prerequisites

- **For Local Mode:** Docker + Docker Compose v2, Go `1.22+` (for `simulator-go`), `make`.
- **For Azure AKS Mode:**
  - Active Azure subscription (`az login`)
  - Azure CLI (`az`)
  - Terraform `>= 1.6.0`
  - `kubectl`

---

## Quick Start — Local Demo (Docker Compose)

Use this mode to run and verify the full stack locally in under 1 minute (also serves as an offline fallback):

```bash
# 1. Build and start all services (Postgres, Redis, Go Gateway, FastAPI Backend)
make local-up

# 2. Verify backend health
curl -s http://localhost:8000/healthz
# Expected: {"status":"ok"}

# 3. Run 50 simulated charging stations against the local gateway
make local-sim

# 4. Inspect recorded transactions via REST API or Swagger UI (http://localhost:8000/docs)
curl -s http://localhost:8000/api/transactions | head -c 400

# 5. Stop and remove containers
make local-down
```

---

## Cloud Deployment — Azure AKS & Terraform

### Step 1: Authenticate & Provision Azure Infrastructure

```bash
az login --use-device-code
export ARM_SUBSCRIPTION_ID="<YOUR_AZURE_SUBSCRIPTION_ID>"
az account set --subscription "$ARM_SUBSCRIPTION_ID"

# Ensure required Azure resource providers are registered
for ns in Microsoft.ContainerService Microsoft.ContainerRegistry Microsoft.Compute Microsoft.Network; do
  az provider register --namespace "$ns"
done

# Initialize, validate, and apply Terraform (provisions RG, ACR, AKS, AcrPull RBAC)
make tf-apply
```

Connect `kubectl` to the provisioned AKS cluster and verify node readiness:

```bash
make aks-creds
kubectl get nodes
# Expected: aks-system-...   Ready   <none>   v1.36.x
```

### Step 2: Build & Push Images to Azure Container Registry

```bash
make acr-push
```
![ACR Image Push](docs/images/acr-push.png)


### Step 3: Install NGINX Ingress & Deploy Workloads

```bash
# Install NGINX Ingress Controller (provisions Azure Standard Load Balancer + Public IP)
make ingress-install

# Apply all Kubernetes manifests in k8s/
make k8s-deploy

# Verify all 5 pods (1/1 Running), Bound Azure Disk PVC, and Ingress public IP
make aks-status
```

![AKS Workloads and Gateway Logs](docs/images/k8s-workloads.png)

---

## Verification & Load Testing

Once the AKS cluster is running, verify the entire pipeline end-to-end with three commands:

### 1. Check Public Ingress & Health Endpoint

```bash
make aks-ip
make aks-verify
```

Expected healthcheck response: `HTTP/1.1 200 OK` with `{"status":"ok"}`.

### 2. Run 50-Station OCPP Load Simulation

```bash
make aks-sim
```

Verified cloud benchmark against AKS (`swedencentral`, 1x `Standard_B2ls_v2`, 2x `gateway` pods):

```text
Launching 50 virtual stations -> ws://<INGRESS_IP>/ocpp (samples=5, interval=1s)
[SIM_001] started tx=1 (meterStart=1379 Wh)
...
[SIM_050] stopped tx=50 (meterStop=2728 Wh)
--- Simulation finished in 6.275s ---
Connected: 50 | MeterValues: 250 | Completed Tx: 50 | Errors: 0
```

### 3. Verify Data Persistence & Multi-Replica Load Balancing

- **Swagger UI:** Open `http://<INGRESS_IP>/docs` in a browser and execute `GET /api/transactions` to inspect completed charging sessions and calculated `energy_wh`.
- **Gateway Load Balancing:** Run `make aks-logs` — the `--prefix` output confirms active OCPP WebSocket traffic handled across both `gateway` replicas.

![Swagger UI Transactions Response](docs/images/swagger-api.png)

---

## Day-to-Day Operations & Cost Control

To avoid burning Azure credits when the cluster is idle, pause the AKS compute node between sessions. All Kubernetes manifests and PostgreSQL data on the Azure Managed Disk remain intact:

```bash
# Pause AKS node (~0 compute cost while stopped)
make aks-stop

# Resume AKS node before a demo (takes 2-3 minutes)
make aks-start

# Show all available Makefile shortcuts
make help
```

---

## Operational Runbooks

### 1. AKS Creation Fails with `AllocationFailed`

- **Cause:** Temporary physical host capacity shortage for a specific VM SKU (e.g., `Standard_B2als_v2`) in the target region.
- **Resolution:** Remove the failed cluster (`az aks delete -g rg-ev-csms-dev -n aks-ev-csms-dev --yes`), switch `aks_vm_size` in `infra/terraform/variables.tf` to an alternate family with available vCPU quota (e.g., Intel `Standard_B2ls_v2`), and re-run `terraform apply`.

### 2. NGINX Ingress Rejects `/openapi.json` Path

- **Cause:** Strict path validation in recent `ingress-nginx` admission webhooks rejects literal `.` characters under `Prefix`/`Exact` path types.
- **Resolution:** Configured in `k8s/06-ingress.yaml` using annotation `nginx.ingress.kubernetes.io/use-regex: "true"` and `path: /openapi\.json` with `pathType: ImplementationSpecific`.

### 3. PostgreSQL CrashLoopBackOff on Fresh Azure Disk

- **Cause:** Azure Managed Disks formatted with `ext4` contain a root `lost+found` directory, causing `initdb` to refuse initialization in `/var/lib/postgresql/data`.
- **Resolution:** Set `PGDATA=/var/lib/postgresql/data/pgdata` in `k8s/02-postgres.yaml` so PostgreSQL initializes inside a dedicated subdirectory.

### 4. Gateway or Backend Pod Restarts on Cold Start

- **Cause:** Application pods start faster than PostgreSQL/Redis readiness on initial boot or cluster resume.
- **Resolution:** Expected behavior — Kubernetes `readinessProbe` / `livenessProbe` automatically recover pods once dependencies pass `pg_isready` and `redis-cli ping`. Inspect with `kubectl -n ev-csms describe pod <pod-name>`.

---

## Clean Up

To permanently destroy all Azure resources (Resource Group, AKS cluster, Managed Disks, Load Balancer, and ACR) and stop all charges completely:

```bash
make tf-destroy
```

---

## Author

- **Eduard Byrka** — DevOps / Cloud Infrastructure Engineer