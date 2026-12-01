variable "project_name" {
  description = "Basic name for the project resources"
  type        = string
  default     = "ev-csms"
}

variable "location" {
  description = "Approved Azure region"
  type        = string
  default     = "swedencentral"
}

variable "aks_vm_size" {
  description = "AKS node size (2 vCPU / 4 GiB RAM, Intel x86_64)"
  type        = string
  default     = "Standard_B2ls_v2"
}