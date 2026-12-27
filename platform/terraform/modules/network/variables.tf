variable "compartment_id" {
  type = string
}

variable "name_prefix" {
  type = string
}

variable "dns_label" {
  type    = string
  default = "discareerdev"
}

variable "vcn_cidr" {
  type    = string
  default = "10.20.0.0/16"
}

variable "public_subnet_cidr" {
  type    = string
  default = "10.20.1.0/24"
}

variable "private_app_subnet_cidr" {
  type    = string
  default = "10.20.2.0/24"
}

variable "isolated_data_subnet_cidr" {
  type    = string
  default = "10.20.3.0/24"
}

variable "tags" {
  type    = map(string)
  default = {}
}