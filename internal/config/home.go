package config

// Home mówi, jak ten panel ma się do pozostałych w domu.
type Home struct {
	ID      string   `json:"id,omitempty"`      // stały identyfikator tego Raspberry Pi
	Name    string   `json:"name,omitempty"`    // nazwa, od której zależy adres, np. „Kuchnia”
	Born    int64    `json:"born,omitempty"`    // kiedy ustawiono hasło, w sekundach; 0 to panel sprzed wersji 2.1
	Main    *Link    `json:"main,omitempty"`    // panel główny, jeśli ten jest dołączony
	Members []Member `json:"members,omitempty"` // panele dołączone do tego
}

// Link to połączenie z panelem głównym.
type Link struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Addr  string `json:"addr"` // ostatni znany adres, np. 192.168.1.20
	Token string `json:"token"`
}

// Member to panel dołączony do tego.
type Member struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Token string `json:"token"` // skrót klucza
	Addr  string `json:"addr,omitempty"`
}
