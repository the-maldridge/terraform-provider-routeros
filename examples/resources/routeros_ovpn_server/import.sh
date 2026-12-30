#RouterOS before 7.17, or the server "ovpn-server1" of RouterOS 7.17 and later
terraform import routeros_ovpn_server.server .
#RouterOS 7.17 and later: import a server by its name or its ID
#The command for the ID is -> :put [/interface/ovpn-server/server get [print show-ids]]
terraform import routeros_ovpn_server.udp ovpn-udp
terraform import routeros_ovpn_server.udp *2
