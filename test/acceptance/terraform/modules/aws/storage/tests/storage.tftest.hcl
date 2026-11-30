# The bucket's security baseline and cleanup rules, checked on a plan against
# a mocked provider: no credentials and no calls to AWS. One invariant per
# run, so a failure names the one it breaks.

mock_provider "aws" {}

variables {
  name   = "spaceweave-test-0a1b2c3d"
  region = "eu-west-2"
  principals = {
    conformance = "arn:aws:iam::111122223333:role/spaceweave-conformance"
  }
  store_prefix = "/plans"
}

run "public_access_is_blocked" {
  command = plan

  assert {
    condition = alltrue([
      aws_s3_bucket_public_access_block.blobs.block_public_acls,
      aws_s3_bucket_public_access_block.blobs.block_public_policy,
      aws_s3_bucket_public_access_block.blobs.ignore_public_acls,
      aws_s3_bucket_public_access_block.blobs.restrict_public_buckets,
    ])
    error_message = "the bucket must block every form of public access"
  }
}

run "acls_are_disabled" {
  command = plan

  assert {
    condition     = one(aws_s3_bucket_ownership_controls.blobs.rule).object_ownership == "BucketOwnerEnforced"
    error_message = "the bucket must disable ACLs, so IAM alone decides access"
  }
}

run "objects_are_encrypted" {
  command = plan

  assert {
    condition     = one(one(aws_s3_bucket_server_side_encryption_configuration.blobs.rule).apply_server_side_encryption_by_default).sse_algorithm == "AES256"
    error_message = "the bucket must encrypt every object at rest"
  }
}

run "plain_http_is_refused" {
  command = plan

  assert {
    condition = jsondecode(aws_s3_bucket_policy.blobs.policy).Statement[0] == {
      Sid       = "TLSOnly"
      Effect    = "Deny"
      Principal = "*"
      Action    = "s3:*"
      Resource  = ["arn:aws:s3:::spaceweave-test-0a1b2c3d", "arn:aws:s3:::spaceweave-test-0a1b2c3d/*"]
      Condition = { Bool = { "aws:SecureTransport" = "false" } }
    }
    error_message = "the bucket policy must refuse every request without TLS"
  }
}

run "principals_get_this_bucket_only" {
  command = plan

  assert {
    condition = alltrue([
      for s in slice(jsondecode(aws_s3_bucket_policy.blobs.policy).Statement, 1, 3) :
      s.Effect == "Allow" &&
      s.Principal == { AWS = ["arn:aws:iam::111122223333:role/spaceweave-conformance"] } &&
      alltrue([for r in flatten([s.Resource]) : r == "arn:aws:s3:::spaceweave-test-0a1b2c3d" || r == "arn:aws:s3:::spaceweave-test-0a1b2c3d/*"])
    ])
    error_message = "the bucket policy must grant every principal given, on this bucket and its objects only"
  }

  assert {
    condition = toset(flatten([for s in slice(jsondecode(aws_s3_bucket_policy.blobs.policy).Statement, 1, 3) : s.Action])) == toset([
      "s3:AbortMultipartUpload", "s3:DeleteObject", "s3:GetObject", "s3:ListMultipartUploadParts", "s3:PutObject",
      "s3:ListBucket", "s3:ListBucketMultipartUploads",
    ])
    error_message = "the principals get the object and listing actions the s3 backend uses, and no bucket administration"
  }
}

run "every_resource_is_in_the_region_given" {
  command = plan

  assert {
    condition = alltrue([
      aws_s3_bucket.blobs.region == "eu-west-2",
      aws_s3_bucket_ownership_controls.blobs.region == "eu-west-2",
      aws_s3_bucket_public_access_block.blobs.region == "eu-west-2",
      aws_s3_bucket_server_side_encryption_configuration.blobs.region == "eu-west-2",
      aws_s3_bucket_lifecycle_configuration.blobs.region == "eu-west-2",
      aws_s3_bucket_policy.blobs.region == "eu-west-2",
    ])
    error_message = "every resource must be managed in the region given, not the provider's default"
  }
}

run "abandoned_uploads_expire_under_the_normalised_prefix" {
  command = plan

  assert {
    condition     = one(aws_s3_bucket_lifecycle_configuration.blobs.rule[0].filter).prefix == "plans/_uploads/"
    error_message = "the upload-part rule must match the prefix as the backend normalises it: no leading slash, one trailing slash"
  }

  assert {
    condition     = one(aws_s3_bucket_lifecycle_configuration.blobs.rule[1].abort_incomplete_multipart_upload).days_after_initiation == 1
    error_message = "incomplete multipart uploads must be aborted after a day"
  }
}

run "expiring_prefixes_get_a_rule_each" {
  command = plan

  variables {
    expiring_prefixes = { "conformance/" = 1 }
  }

  assert {
    condition = (
      aws_s3_bucket_lifecycle_configuration.blobs.rule[2].id == "expire-conformance/" &&
      one(aws_s3_bucket_lifecycle_configuration.blobs.rule[2].expiration).days == 1
    )
    error_message = "each expiring prefix must get its own expiry rule"
  }
}

run "an_empty_principal_map_is_refused" {
  command = plan

  variables {
    principals = {}
  }

  expect_failures = [var.principals]
}

run "a_principal_that_is_not_a_role_is_refused" {
  command = plan

  variables {
    principals = { conformance = "arn:aws:iam::111122223333:user/someone" }
  }

  expect_failures = [var.principals]
}
