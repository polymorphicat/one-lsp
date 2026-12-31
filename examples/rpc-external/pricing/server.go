package pricing

import "context"

type Server struct{}
type Request struct{ ID string }
type Response struct{ Cents int64 }

func (s *Server) Quote(ctx context.Context, req *Request) (*Response, error) {
	return &Response{Cents: 199}, nil
}
