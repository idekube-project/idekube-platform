package main

import (
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/idekube-project/idekube-platform/internal/apiannotations"
)

const ruleAuthz = "authz"

func checkAuthorization(files *protoregistry.Files) []finding {
	var findings []finding
	for _, file := range platformFiles(files) {
		services := file.Services()
		for i := range services.Len() {
			service := services.Get(i)
			if !apiannotations.RequiresAuthorization(service) {
				continue
			}
			methods := service.Methods()
			for j := range methods.Len() {
				if _, err := apiannotations.MethodAuthorization(methods.Get(j)); err != nil {
					findings = append(findings, newFinding(methods.Get(j), ruleAuthz, err.Error()))
				}
			}
		}
	}
	return findings
}
