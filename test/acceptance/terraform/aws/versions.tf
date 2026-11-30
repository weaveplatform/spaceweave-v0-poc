terraform {
  required_version = ">= 1.17.2"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.74"
    }
    random = {
      source  = "hashicorp/random"
      version = "~> 3.9.1"
    }
  }
}

# Credentials come from the AWS SDK chain: your own `aws login` session.
provider "aws" {
  region = var.region
  default_tags {
    tags = {
      managed-by = "spaceweave-acceptance-terraform"
    }
  }
}
