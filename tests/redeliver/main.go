// Replay an already committed synthetic scheduler offer. Test-only, no listener.
package main
import(
 "context"
 "encoding/json"
 "os"
 "github.com/xuboboo/AIOps/backend/pkg/infra"
 p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
)
func main(){
 var req struct{ Broker infra.Broker; Offer p.Offer; Pool string }
 if json.NewDecoder(os.Stdin).Decode(&req)!=nil{os.Exit(1)}
 if req.Broker.Endpoint!="rabbitmq:5671"||req.Broker.User!="platform"{os.Exit(2)}
 req.Broker.Send(context.Background(),req.Pool,req.Offer.Job,req.Offer)
}
