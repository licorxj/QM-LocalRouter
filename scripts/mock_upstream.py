"""本地 mock OpenAI 上游，用于端到端转发验证。"""
from http.server import BaseHTTPRequestHandler, HTTPServer
import json

class H(BaseHTTPRequestHandler):
    def do_POST(self):
        n = int(self.headers.get('Content-Length', 0))
        body = json.loads(self.rfile.read(n) or b'{}')
        stream = body.get('stream', False)
        model = body.get('model', '?')
        if stream:
            self.send_response(200)
            self.send_header('Content-Type', 'text/event-stream')
            self.end_headers()
            for chunk in ["Hello", " from", " mock"]:
                self.wfile.write(("data: " + json.dumps({"id":"chatcmpl-mock","object":"chat.completion.chunk","model":model,"choices":[{"index":0,"delta":{"content":chunk},"finish_reason":None}]}) + "\n\n").encode())
            self.wfile.write(("data: " + json.dumps({"id":"chatcmpl-mock","object":"chat.completion.chunk","model":model,"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":3,"total_tokens":8}}) + "\n\n").encode())
            self.wfile.write(b"data: [DONE]\n\n")
        else:
            resp = {"id":"chatcmpl-mock","object":"chat.completion","model":model,
                    "choices":[{"index":0,"message":{"role":"assistant","content":"Hello from mock"},"finish_reason":"stop"}],
                    "usage":{"prompt_tokens":5,"completion_tokens":3,"total_tokens":8}}
            data = json.dumps(resp).encode()
            self.send_response(200)
            self.send_header('Content-Type','application/json')
            self.send_header('Content-Length',str(len(data)))
            self.end_headers()
            self.wfile.write(data)
    def log_message(self, *a): pass

if __name__ == '__main__':
    HTTPServer(('127.0.0.1', 12999), H).serve_forever()
