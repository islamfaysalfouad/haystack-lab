variable "region" {
  description = "AWS region"
  type        = string
  default     = "eu-central-1"
}

variable "aws_profile" {
  description = "AWS CLI profile (the IAM user haystack-dev)"
  type        = string
  default     = "haystack"
}

variable "key_name" {
  description = "Existing EC2 key pair (created once by hand, kept across destroy)"
  type        = string
  default     = "haystack-key"
}

variable "my_ip_cidr" {
  description = "Your public IP as a /32, e.g. 41.69.1.2/32. Only this address may SSH in."
  type        = string

  validation {
    condition     = can(cidrhost(var.my_ip_cidr, 0)) && endswith(var.my_ip_cidr, "/32")
    error_message = "my_ip_cidr must be a single address in CIDR form, like 1.2.3.4/32."
  }
}

variable "instance_type" {
  description = "Same size for all three machines (the Free plan rejects t3.medium)"
  type        = string
  default     = "t3.small"
}

variable "vpc_cidr" {
  type    = string
  default = "10.0.0.0/16"
}

variable "subnet_cidr" {
  type    = string
  default = "10.0.1.0/24"
}

# Static private IPs. The compose files hard-code these, so they must not change.
variable "private_ips" {
  type = map(string)
  default = {
    data = "10.0.1.10"
    app  = "10.0.1.20"
    edge = "10.0.1.30"
  }
}
