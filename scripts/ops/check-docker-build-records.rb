#!/usr/bin/env ruby
require 'yaml'

setting = 'DOCKER_BUILD_RECORD_UPLOAD'
workflows = Dir['.github/workflows/*.{yml,yaml}']
abort 'Docker build record gate: no workflow files found' if workflows.empty?

violations = 0
workflows.sort.each do |file|
  begin
    workflow = YAML.safe_load_file(file, aliases: true)
  rescue Psych::Exception
    warn "#{file}: unable to parse workflow YAML"
    violations += 1
    next
  end

  workflow.fetch('jobs').each_value do |job|
    job.fetch('steps', []).each_with_index do |step, index|
      next unless step['uses'].to_s.match?(%r{\Adocker/build-push-action@}i)

      # A narrower Actions environment overrides the broader configuration.
      value = [step, job, workflow].find { |scope| scope.fetch('env', {}).key?(setting) }
      next if value && value.fetch('env').fetch(setting).to_s == 'false'

      warn "#{file}: Docker build at step #{index + 1} must set #{setting} to false"
      violations += 1
    end
  end
end

exit 1 if violations.positive?

puts 'Docker build record gate: automatic uploads disabled'
