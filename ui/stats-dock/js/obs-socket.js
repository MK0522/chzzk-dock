export const OBS_LOOPBACK_HOSTS = ['127.0.0.1', '[::1]'];
export const POLL_INTERVAL = 500;
export const MAX_LOADING_RETRIES = 3;

export function createObsSocketClient({
  api,
  webSocketCtor,
  perfNow,
  setTimeoutFn,
  clearTimeoutFn,
  consoleObj,
  onConnectionState,
  onMessage
}) {
  let obsConnectionAttempt = 0;
  let obsLoopbackIndex = 0;
  let ws = null;
  let isConnected = false;
  let pollTimer = null;
  let reqSeq = 0;
  let expectedNextPoll = 0;
  let reconnectAttempts = 0;
  let hasEverConnected = false;
  let wsReconnectTimer = null;
  let lastObsHandshakeFailure = '';

  async function handleHello() {
    const identifyData = {
      rpcVersion: 1,
      eventSubscriptions: 1023
    };
    if (ws && ws.readyState === webSocketCtor.OPEN) {
      ws.send(JSON.stringify({
        op: 1,
        d: identifyData
      }));
    }
  }

  function sendReq(requestType, requestData = {}) {
    if (!ws || ws.readyState !== webSocketCtor.OPEN) return;
    reqSeq++;
    ws.send(JSON.stringify({
      op: 6,
      d: {
        requestType,
        requestId: `${requestType}-${reqSeq}`,
        requestData
      }
    }));
  }

  function schedulePoll() {
    clearTimeoutFn(pollTimer);
    if (!isConnected) return;

    if (ws?.readyState === webSocketCtor.OPEN) {
      ws.send(JSON.stringify({
        op: 8,
        d: {
          requestId: `StatsPoll-${++reqSeq}`,
          haltOnFailure: false,
          requests: [
            { requestType: 'GetStats' },
            { requestType: 'GetStreamStatus' },
            { requestType: 'GetRecordStatus' }
          ]
        }
      }));
    }

    const now = perfNow();
    if (!expectedNextPoll) {
      expectedNextPoll = now + POLL_INTERVAL;
    }
    const drift = now - expectedNextPoll;
    expectedNextPoll += POLL_INTERVAL;

    const nextDelay = Math.max(0, POLL_INTERVAL - drift);

    // 백그라운드 탭 절전 등으로 오차가 심하게 누적된 경우 기준점 재설정
    if (drift > POLL_INTERVAL * 2) {
      expectedNextPoll = now + POLL_INTERVAL;
    }

    pollTimer = setTimeoutFn(schedulePoll, nextDelay);
  }

  function scheduleObsReconnect() {
    if (wsReconnectTimer) {
      clearTimeoutFn(wsReconnectTimer);
      wsReconnectTimer = null;
    }
    const delayMs = Math.min(10000, 2000 * Math.pow(2, Math.max(0, Math.min(reconnectAttempts - 1, 3))));
    wsReconnectTimer = setTimeoutFn(() => {
      wsReconnectTimer = null;
      connectOBS();
    }, delayMs);
  }

  async function connectOBS() {
    const attempt = ++obsConnectionAttempt;
    if (wsReconnectTimer) {
      clearTimeoutFn(wsReconnectTimer);
      wsReconnectTimer = null;
    }
    if (ws) {
      try { ws.onclose = null; ws.onerror = null; ws.close(); } catch (_) {}
    }
    isConnected = false;
    expectedNextPoll = 0;
    if (!hasEverConnected && reconnectAttempts === 0) {
      onConnectionState('connecting');
    }
    let port = 4455;
    try {
      const response = await Promise.race([
        api.getObsWsDiagnosis(),
        new Promise((_, reject) => setTimeoutFn(() => reject(new Error('OBS 설정 조회 시간 초과')), 2000))
      ]);
      if (response.ok) {
        const diagnosis = await response.json();
        if (diagnosis.configFound && Number.isInteger(diagnosis.configuredPort) && diagnosis.configuredPort >= 1 && diagnosis.configuredPort <= 65535) {
          port = diagnosis.configuredPort;
        }
      }
    } catch (_) { /* 기본 포트로 연결 후 재시도 시 다시 조회 */ }
    if (attempt !== obsConnectionAttempt) return;
    let phase = 'WebSocket 접속';
    const url = `ws://${OBS_LOOPBACK_HOSTS[obsLoopbackIndex]}:${port}`;
    function tryOtherAddress() {
      obsLoopbackIndex = (obsLoopbackIndex + 1) % OBS_LOOPBACK_HOSTS.length;
    }
    try {
      const socket = new webSocketCtor(url);
      ws = socket;
      const handshakeTimer = setTimeoutFn(() => {
        if (ws === socket && !isConnected) socket.close();
      }, 4000);

      socket.onopen = () => { phase = 'OBS Hello 대기'; };

      ws.onmessage = async (e) => {
        if (ws !== socket) return;
        try {
          const msg = JSON.parse(e.data);
          if (msg.op === 0) {
            phase = msg.d?.authentication ? 'OBS 인증 응답 대기' : 'OBS 연결 확인 대기';
            await handleHello(msg.d);
          } else if (msg.op === 2) {
            clearTimeoutFn(handshakeTimer);
            lastObsHandshakeFailure = '';
            isConnected = true;
            hasEverConnected = true;
            reconnectAttempts = 0;
            onConnectionState('connected');
            expectedNextPoll = perfNow() + POLL_INTERVAL;
            sendReq('GetVideoSettings');
            sendReq('GetRecordDirectory');
            sendReq('GetProfileList');
            schedulePoll();
          } else {
            onMessage(msg);
          }
        } catch (err) {
          consoleObj.warn('[Stats] Message error:', err);
        }
      };

      ws.onclose = event => {
        clearTimeoutFn(handshakeTimer);
        if (ws !== socket) return;
        if (!isConnected) {
          lastObsHandshakeFailure = `${url} · ${phase} 실패 (종료 코드 ${event.code})`;
          tryOtherAddress();
        }
        isConnected = false;
        expectedNextPoll = 0;
        clearTimeoutFn(pollTimer);
        reconnectAttempts++;
        if (reconnectAttempts <= MAX_LOADING_RETRIES) {
          onConnectionState('retrying', reconnectAttempts);
        } else {
          onConnectionState('disconnected');
        }
        scheduleObsReconnect();
      };

      ws.onerror = () => {
        if (ws && ws.readyState !== webSocketCtor.CLOSED && ws.readyState !== webSocketCtor.CLOSING) {
          try { ws.close(); } catch (_) {}
        }
      };
    } catch (_) {
      lastObsHandshakeFailure = `${url} · ${phase} 실패`;
      tryOtherAddress();
      reconnectAttempts++;
      if (reconnectAttempts <= MAX_LOADING_RETRIES) {
        onConnectionState('retrying', reconnectAttempts);
      } else {
        onConnectionState('disconnected');
      }
      scheduleObsReconnect();
    }
  }

  function dispose() {
    // Invalidate a connection still waiting for the OBS port lookup.
    obsConnectionAttempt++;
    isConnected = false;
    clearTimeoutFn(wsReconnectTimer);
    clearTimeoutFn(pollTimer);
    wsReconnectTimer = pollTimer = null;
    const socket = ws;
    ws = null;
    try { socket?.close(); } catch (_) {}
  }

  return {
    connectOBS,
    sendReq,
    schedulePoll,
    dispose,
    isOpen: () => Boolean(ws && ws.readyState === webSocketCtor.OPEN && isConnected),
    getLastHandshakeFailure: () => lastObsHandshakeFailure
  };
}
