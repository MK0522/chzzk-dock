package app

import "sync"

// Serializes the local remote, hotkey, and automatic paths so each decision
// checks the latest state before sending a postpone request.
var adPostponeMu sync.Mutex
