# The acceptance role's trust and the components' grants, checked on a plan
# against a mocked provider: no credentials and no calls to AWS.

mock_provider "aws" {}
mock_provider "random" {}

# A mocked provider leaves ARNs unknown at plan, so the provider and role
# get the values AWS would return.
override_resource {
  target          = aws_iam_openid_connect_provider.github
  override_during = plan
  values = {
    arn = "arn:aws:iam::111122223333:oidc-provider/token.actions.githubusercontent.com"
  }
}

override_resource {
  target          = aws_iam_role.acceptance
  override_during = plan
  values = {
    arn = "arn:aws:iam::111122223333:role/spaceweave/spaceweave-acceptance"
  }
}

# The bucket name, and so the bucket policy, takes the random suffix.
override_resource {
  target          = random_id.blobs
  override_during = plan
  values = {
    hex = "0a1b2c3d"
  }
}

run "trust_pins_the_environment_subject" {
  command = plan

  assert {
    condition     = jsondecode(aws_iam_role.acceptance.assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:sub"] == "repo:weaveplatform@336817058/spaceweave-v0-poc@1456470551:environment:acceptance"
    error_message = "the role must trust the acceptance environment of this repository only"
  }

  assert {
    condition = (
      length(jsondecode(aws_iam_role.acceptance.assume_role_policy).Statement) == 1 &&
      jsondecode(aws_iam_role.acceptance.assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:aud"] == "sts.amazonaws.com" &&
      !can(jsondecode(aws_iam_role.acceptance.assume_role_policy).Statement[0].Condition.StringLike)
    )
    error_message = "the trust is one statement matching audience and subject exactly, with no wildcard"
  }

  assert {
    condition     = one(aws_iam_openid_connect_provider.github).client_id_list == toset(["sts.amazonaws.com"])
    error_message = "the OIDC provider must accept STS's audience only"
  }
}

run "the_storage_component_grants_the_role" {
  command = plan

  assert {
    condition     = jsondecode(module.storage.policy).Statement[1].Principal == { AWS = ["arn:aws:iam::111122223333:role/spaceweave/spaceweave-acceptance"] }
    error_message = "the bucket policy must grant the acceptance role, so its rights end with the bucket"
  }

  assert {
    condition     = output.github_variables.ACCEPTANCE_S3_BUCKET == "spaceweave-acceptance-blobs-0a1b2c3d"
    error_message = "the bucket must be named <name>-blobs-<8 hex>"
  }
}

run "an_existing_oidc_provider_is_reused" {
  command = plan

  variables {
    github_oidc_provider_arn = "arn:aws:iam::111122223333:oidc-provider/token.actions.githubusercontent.com"
  }

  assert {
    condition     = length(aws_iam_openid_connect_provider.github) == 0
    error_message = "with an existing provider given, none may be created: an account holds one per URL"
  }

  assert {
    condition     = jsondecode(aws_iam_role.acceptance.assume_role_policy).Statement[0].Principal.Federated == "arn:aws:iam::111122223333:oidc-provider/token.actions.githubusercontent.com"
    error_message = "the trust must name the existing provider"
  }
}

run "local_testers_are_granted_the_bucket" {
  command = plan

  variables {
    local_tester_role_arns = ["arn:aws:iam::111122223333:role/developer"]
  }

  assert {
    condition     = contains(jsondecode(module.storage.policy).Statement[1].Principal.AWS, "arn:aws:iam::111122223333:role/developer")
    error_message = "a local tester's role must be granted the bucket's objects"
  }
}

run "the_region_reaches_the_workflow_variables" {
  command = plan

  assert {
    condition     = output.github_variables.ACCEPTANCE_AWS_REGION == "eu-west-2"
    error_message = "the region variable must reach ACCEPTANCE_AWS_REGION"
  }
}
