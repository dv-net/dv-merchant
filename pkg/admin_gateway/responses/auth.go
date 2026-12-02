package responses

type Result[T InitAuthResponse | InitOwnerTgResponse | CheckMyIPResponse | []RatesResponse] struct {
	Data    T      `json:"data"`
	Message string `json:"message"`
}

type InitAuthResponse struct {
	Link  string `json:"link"`
	Token string `json:"token"`
}

type InitOwnerTgResponse struct {
	Link string `json:"link"`
}
