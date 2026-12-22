package lan

// Texts are the texts of the findings, for the translations.
var Texts = []string{
	"this computer is on no private network (10.x, 172.16-31.x, 192.168.x): nothing to look at",
	"FTP sends passwords unencrypted",
	"Telnet sends passwords unencrypted and is how botnets take over cameras and routers",
	"shared folders: check who may open them",
	"camera video: often without a password, or with the maker's",
	"MQTT, often without a password: whoever is on the network may read and send smart-home commands",
	"the Docker API without TLS: whoever reaches it runs anything as root on that device",
	"a database open to the whole network",
	"remote desktop: keep it to the computers that need it, with strong passwords",
	"VNC: its passwords are short, and often there is none",
	"Redis is usually without a password: whoever reaches it can read and change its data, often the device too",
	"MongoDB without a password is how databases get wiped for ransom",
	"new: not seen in an earlier overview",
	"the router's settings page is over plain HTTP: its password crosses the network unencrypted (on Wi-Fi too)",
	"the router (%s) did not answer",
	"%s answers with the router's MAC address (%s): either the router has more addresses, or a device pretends to be the router (ARP spoofing) to see the traffic",
	"the network is %s: only %s, around this computer, was looked at",
}
