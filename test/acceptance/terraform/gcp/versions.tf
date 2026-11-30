terraform {
  required_version = ">= 1.17.2"
  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "~> 8.12"
    }
    random = {
      source  = "hashicorp/random"
      version = "~> 3.9.1"
    }
  }
}

# Credentials are Application Default Credentials: your own
# `gcloud auth application-default login`.
provider "google" {
  project = var.project_id
  region  = var.location
}
