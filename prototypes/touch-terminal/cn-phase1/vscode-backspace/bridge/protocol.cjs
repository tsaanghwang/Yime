'use strict';
const { createHmac, timingSafeEqual } = require('node:crypto');
const { TextDecoder } = require('node:util');
const maxFrame = 65536;
function channel(socket, secret, role) {
  if (!/^[0-9a-f]{64}$/.test(secret)) throw Error('missing capability');
  let sent = 0,
    received = 0,
    closed = false,
    buf = Buffer.alloc(0),
    waiting;
  const peer = role === 'host' ? 'relay' : 'host';
  const tag = (sender, n, body) =>
    createHmac('sha256', secret)
      .update('CN55/1/' + sender + '/' + n + '/')
      .update(body)
      .digest();
  function close() {
    if (closed) return;
    closed = true;
    socket.destroy();
    if (waiting) waiting.reject(Error('channel stopped'));
  }
  function send(data) {
    const body = Buffer.from(JSON.stringify(data));
    if (closed || body.length > maxFrame) throw Error('no channel');
    const len = Buffer.alloc(4);
    len.writeUInt32BE(body.length);
    socket.write(Buffer.concat([len, tag(role, ++sent, body), body]));
  }
  function read(ms = 4000) {
    if (closed || waiting) return Promise.reject(Error('unavailable'));
    return new Promise((resolve, reject) => {
      const timer = setTimeout(close, ms);
      waiting = {
        resolve: (v) => {
          clearTimeout(timer);
          resolve(v);
        },
        reject: (e) => {
          clearTimeout(timer);
          reject(e);
        },
      };
    });
  }
  socket
    .on('error', close)
    .on('close', close)
    .on('end', close)
    .on('data', (chunk) => {
      if (closed || !waiting || chunk.length + buf.length > maxFrame + 36) return close();
      buf = Buffer.concat([buf, chunk]);
      if (buf.length < 4) return;
      const size = buf.readUInt32BE();
      if (size > maxFrame || size === 0 || buf.length > 36 + size) return close();
      if (buf.length < 36 + size) return;
      const body = buf.subarray(36);
      if (!timingSafeEqual(tag(peer, ++received, body), buf.subarray(4, 36))) return close();
      try {
        const data = JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(body));
        const pending = waiting;
        waiting = null;
        buf = Buffer.alloc(0);
        pending.resolve(data);
      } catch {
        close();
      }
    });
  return {
    send,
    read,
    close,
    async call(data, ms) {
      send(data);
      return read(ms);
    },
  };
}
module.exports = { channel };
