package kernel

import (
	"context"
	"fmt"
	"slices"

	"google.golang.org/grpc"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
)

// Registrar assembles the one Engine service of the protocol from the methods each
// module serves, so modules stay separate while SDKs see a single service.
type Registrar struct {
	module string
	owners map[string]string
	impls  map[string]agentosv1.EngineServer
	errs   []error
}

// NewRegistrar creates an empty registrar.
func NewRegistrar() *Registrar {
	return &Registrar{owners: map[string]string{}, impls: map[string]agentosv1.EngineServer{}}
}

// Engine serves the named Engine methods with impl; a method may have only one owner.
func (r *Registrar) Engine(impl agentosv1.EngineServer, methods ...string) {
	for _, method := range methods {
		if !engineMethod(method) {
			r.errs = append(r.errs, fmt.Errorf("module %s serves unknown method %s", r.module, method))
			continue
		}
		if owner, taken := r.owners[method]; taken {
			r.errs = append(r.errs, fmt.Errorf("modules %s and %s both serve %s", owner, r.module, method))
			continue
		}
		r.owners[method] = r.module
		r.impls[method] = impl
	}
}

// Register adds the assembled Engine service to a gRPC server; unclaimed methods answer Unimplemented.
func (r *Registrar) Register(s *grpc.Server) error {
	if len(r.errs) > 0 {
		return r.errs[0]
	}
	desc := agentosv1.Engine_ServiceDesc
	desc.Methods = nil
	desc.Streams = nil
	for _, m := range agentosv1.Engine_ServiceDesc.Methods {
		owner, handler := r.impl(m.MethodName), m.Handler
		desc.Methods = append(desc.Methods, grpc.MethodDesc{
			MethodName: m.MethodName,
			Handler: func(_ any, ctx context.Context, dec func(any) error, icpt grpc.UnaryServerInterceptor) (any, error) {
				return handler(owner, ctx, dec, icpt)
			},
		})
	}
	for _, st := range agentosv1.Engine_ServiceDesc.Streams {
		owner, handler := r.impl(st.StreamName), st.Handler
		st.Handler = func(_ any, stream grpc.ServerStream) error { return handler(owner, stream) }
		desc.Streams = append(desc.Streams, st)
	}
	s.RegisterService(&desc, agentosv1.UnimplementedEngineServer{})
	return nil
}

// impl returns a method's owner, or a server that answers Unimplemented.
func (r *Registrar) impl(method string) agentosv1.EngineServer {
	if impl, ok := r.impls[method]; ok {
		return impl
	}
	return agentosv1.UnimplementedEngineServer{}
}

// engineMethod reports whether the Engine service has a method of this name.
func engineMethod(name string) bool {
	desc := agentosv1.Engine_ServiceDesc
	return slices.ContainsFunc(desc.Methods, func(m grpc.MethodDesc) bool { return m.MethodName == name }) ||
		slices.ContainsFunc(desc.Streams, func(s grpc.StreamDesc) bool { return s.StreamName == name })
}
