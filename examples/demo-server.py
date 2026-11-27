#!/usr/bin/env python3
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json, threading
lock=threading.Lock(); ledger={}
class Handler(BaseHTTPRequestHandler):
    def respond(self,status,data):
        raw=json.dumps(data).encode();self.send_response(status);self.send_header('Content-Type','application/json');self.send_header('Content-Length',str(len(raw)));self.end_headers();self.wfile.write(raw)
    def do_GET(self):
        if self.path=='/health': self.respond(200,{'status':'ok'})
        elif self.path=='/ledger':
            with lock: data={'entries':len(ledger),'balance':sum(ledger.values())}
            self.respond(200,data)
        else:self.respond(404,{'error':'not found'})
    def do_POST(self):
        if self.path!='/deposit':return self.respond(404,{'error':'not found'})
        key=self.headers.get('Idempotency-Key');
        if not key:return self.respond(400,{'error':'idempotency key required'})
        try:
            n=int(self.headers.get('Content-Length','0'))
            if not 0<n<=8192:raise ValueError()
            amount=json.loads(self.rfile.read(n))['amount']
            if type(amount) is not int or amount<=0:raise ValueError()
        except (ValueError,KeyError,TypeError):return self.respond(400,{'error':'invalid amount'})
        with lock:
            if key in ledger and ledger[key]!=amount:return self.respond(409,{'error':'idempotency conflict'})
            ledger.setdefault(key,amount)
        self.respond(200,{'status':'credited','amount':amount})
print('Sandbox payment service: http://127.0.0.1:18080',flush=True)
ThreadingHTTPServer(('127.0.0.1',18080),Handler).serve_forever()
