---
page_title: "Selectel: selectel_secretsmanager_certificate_v1"
description: |-
  Creates and manages a certificate in Certificates Manager using public API v1.
---

# selectel\_secretsmanager\_certificate_v1

Creates and manages a certificate in Certificates Manager using public API v1. For more information about certificates, see the [official Selectel documentation](https://docs.selectel.ru/en/certificates-manager/certificates/user-certificates/). Versions cannot be deleted individually through this resource. Destroying the resource deletes the entire certificate, including its versions. The API refuses deletion while consumers are attached; remove the consumer associations before destroying the resource.

## Example Usage

### Upload certificate and private key from files

```terraform
resource "selectel_secretsmanager_certificate_v1" "certificate_1" {
  name         = "certificate"
  certificates = [file("./_cert.pem")]
  private_key  = file("./_private_key.pem")
  project_id   = selectel_vpc_project_v2.project_1.id
}
```

### Upload certificate and private key using heredoc

```terraform
resource "selectel_secretsmanager_certificate_v1" "certificate_1" {
  name = "certificate"
  certificates = [
    <<-EOF
      -----BEGIN CERTIFICATE-----
      ...
      -----END CERTIFICATE-----
      EOF
  ]
  private_key = <<-EOF
  -----BEGIN PRIVATE KEY-----
  ...
  -----END PRIVATE KEY-----
  EOF
  project_id  = selectel_vpc_project_v2.project_1.id
}
```

### Upload a new version of the certificate without activating it

```terraform
resource "selectel_secretsmanager_certificate_v1" "certificate_1" {
  name         = "certificate"
  certificates = [file("./_cert.pem")]
  private_key  = file("./_private_key.pem")
  project_id   = selectel_vpc_project_v2.project_1.id
  is_current   = false
}
```

## Argument Reference

* `name` - (Required) Certificate name. Changing only the name does not create a new version of the certificate.

* `certificates` - (Required) List of certificates forming the PEM certificate chain, including the primary certificate and any intermediate or root certificates. Each certificate must begin with `-----BEGIN CERTIFICATE-----` and end with `-----END CERTIFICATE-----`. Changing this argument or `private_key` uploads a new version containing both configured values; activation depends on `is_current`.

* `private_key` - (Required, Sensitive) PEM-encoded private key matching the primary certificate. Supported formats include PKCS#8 (`BEGIN PRIVATE KEY`), PKCS#1 (`BEGIN RSA PRIVATE KEY`), and EC (`BEGIN EC PRIVATE KEY`), with matching PEM end markers. Changing this argument uploads a new version together with the configured `certificates`. The private key is stored in Terraform state, even though it is marked sensitive.

* `project_id` - (Required) Unique identifier of the associated project. Retrieved from the [selectel_vpc_project_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/resources/vpc_project_v2) resource. Learn more about [Projects](https://docs.selectel.ru/en/access-control/projects/about-projects/). Changing this creates a new certificate and deletes the existing certificate and all its versions.

* `is_current` - (Optional) Specifies whether a new version of the certificate is activated when the resource content is updated. The default value is `true`. The first version is always active. Changing only this argument does not switch the active version. To activate an existing version, use Certificates Manager outside Terraform. The `certificates` and `private_key` arguments retain the last content uploaded by Terraform.

## Attributes Reference

* `dns_names` - Domain names covered by the active certificate. The common name is returned when the certificate has no Subject Alternative Names.

* `id` - Unique identifier of the certificate.

* `issued_by` - Information about the certificate issuer:

  * `country` - List of issuer country names or codes.

  * `locality` - List of issuer localities.

  * `serial_number` - Serial number in the issuer's distinguished name.

  * `street_address` - List of issuer street addresses.

* `serial` - Certificate serial number assigned by the Certificate Authority (CA) which issued the certificate.

* `validity` - Certificate validity and basic constraints:

  * `basic_constraints` - Indicates whether the certificate chain satisfies basic certificate authority constraints.

  * `not_before` - Effective date and time of the certificate in RFC 3339 format.

  * `not_after` - Expiration date and time of the certificate in RFC 3339 format.

* `version` - Number of the active version, which may differ from the latest uploaded version.

## Import

You can import a certificate:

```shell
export OS_DOMAIN_NAME=<account_id>
export OS_USERNAME=<username>
export OS_PASSWORD=<password>
export OS_AUTH_URL=<auth_url>
export OS_REGION_NAME=<auth_region>
export INFRA_PROJECT_ID=<selectel_project_id>
terraform import selectel_secretsmanager_certificate_v1.certificate_1 <certificate_id>
```

where:

* `<account_id>` — Selectel account ID. The account ID is in the top right corner of the [Control panel](https://my.selectel.ru/). Learn more about [Registration](https://docs.selectel.ru/en/account/registration/).

* `<username>` — Name of the service user. To get the name, in the [Control panel](https://my.selectel.ru/iam/service-users), go to **IAM** ⟶ **Service users** ⟶ copy the name of the required user. Learn more about [Service users](https://docs.selectel.ru/en/access-control/users/about/user-types/).

* `<password>` — Password of the service user.

* `<auth_url>` — Authentication endpoint used by the provider. Obtain it from the [list of URLs](https://docs.selectel.ru/en/api/urls/).

* `<auth_region>` — Authentication region matching the selected authentication endpoint. Use the value from your configured provider.

* `<selectel_project_id>` — Unique identifier of the associated project. To get the ID, in the [Control panel](https://my.selectel.ru/iam/projects), go to **IAM** ⟶ **Projects** ⟶ copy the ID of the required project. The service user must have access to this project. You can set the provider's `project_id` argument instead of `INFRA_PROJECT_ID`. Learn more about [Projects](https://docs.selectel.ru/en/access-control/projects/about-projects/).

* `<certificate_id>` — Unique identifier of the certificate. In the [Control panel](https://my.selectel.ru/certificates/), open **Products** ⟶ **Certificates Manager** ⟶ **Certificates** and copy the certificate ID.

Import reads certificate metadata but does not populate the `certificates` or `private_key` inputs. Restore both PEM inputs in the resource configuration before applying, and review `terraform plan`: supplying missing content after import can upload a new version, whose activation follows `is_current`.
