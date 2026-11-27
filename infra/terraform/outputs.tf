output "edge_public_ip" {
  value = aws_instance.node["edge"].public_ip
}

output "app_public_ip" {
  value = aws_instance.node["app"].public_ip
}

output "data_public_ip" {
  value = aws_instance.node["data"].public_ip
}

output "url" {
  value = "http://${aws_instance.node["edge"].public_ip}/"
}

output "ssh" {
  value = {
    for k, i in aws_instance.node : k => "ssh -i ~/.ssh/haystack-key.pem ubuntu@${i.public_ip}"
  }
}
